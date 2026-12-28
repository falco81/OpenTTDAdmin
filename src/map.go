package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The map is drawn by OpenTTD itself: renderer/openttd loads a copy of the running
// game and draws square pictures of it with the original graphics. Zoom level 0 of
// the renderer is the normal zoom of the game, every further level halves the size.

const (
	mapSlot    = "OpenTTDAdmin-map"
	pictureLen = 512
	gameLevels = 4                // levels drawn by the game, the coarser ones are computed here
	mapFresh   = 3 * time.Minute  // how old a map may get while somebody looks at it
	mapIdle    = 15 * time.Minute // after this time without visitors the renderer ends
)

type mapPicture struct {
	id       string
	taken    time.Time
	loads    int // the loaded game this belongs to
	width    int
	height   int
	levels   int // number of zoom levels
	info     []byte
	overview map[[3]int][]byte // level, column, row

	cmd   *exec.Cmd
	stdin io.Closer
	dir   string
	conns chan net.Conn
	gone  chan struct{}
	once  sync.Once
}

type mapper struct {
	srv *server

	mu      sync.Mutex
	current *mapPicture
	step    string // saving, loading, drawing or empty
	failure string
	lastUse time.Time
	retry   time.Time
}

// build makes a new map in the background unless one is already being made.
func (m *mapper) build() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.step != "" {
		return
	}
	m.step, m.failure = "saving", ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		p, err := m.create(ctx)
		m.mu.Lock()
		old := m.current
		m.step = ""
		if err != nil {
			log.Printf("map: %v", err)
			m.failure, m.retry = err.Error(), time.Now().Add(time.Minute)
			m.mu.Unlock()
			return
		}
		m.current = p
		m.mu.Unlock()
		if old != nil {
			time.AfterFunc(20*time.Second, old.close)
		}
	}()
}

func (m *mapper) progress(step string) {
	m.mu.Lock()
	m.step = step
	m.mu.Unlock()
}

// run ends the renderer when nobody has looked at the map for a while.
func (m *mapper) run(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			m.mu.Lock()
			defer m.mu.Unlock()
			if m.current != nil {
				m.current.close()
			}
			return
		case <-tick.C:
			m.mu.Lock()
			if m.current != nil && time.Since(m.lastUse) > mapIdle {
				m.current.close()
				m.current = nil
			}
			m.mu.Unlock()
		}
	}
}

func (m *mapper) create(ctx context.Context) (_ *mapPicture, err error) {
	s := m.srv
	snap := s.game.snapshot().Game
	if !snap.Connected {
		return nil, errOffline
	}
	save, err := s.saveAs(ctx, mapSlot)
	if err != nil {
		return nil, err
	}
	defer os.Remove(save)
	m.progress("loading")

	p := &mapPicture{id: strconv.FormatInt(time.Now().UnixMilli(), 36), taken: time.Now(), loads: snap.Loads, overview: map[[3]int][]byte{}, gone: make(chan struct{})}
	if p.dir, err = os.MkdirTemp("", "openttdadmin-map-"); err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			p.close()
		}
	}()
	workers := max(1, min(4, runtime.NumCPU()-1))
	socket := filepath.Join(p.dir, "socket")
	os.WriteFile(filepath.Join(p.dir, "openttd.cfg"), []byte("[misc]\ngraphicsset = OpenGFX\nlanguage = english.lng\n[gui]\nautosave_on_exit = false\n"), 0600)
	linkContent(s.cfg, p.dir)
	p.cmd = exec.Command(filepath.Join(s.client().renderer, "openttd"), "-c", filepath.Join(p.dir, "openttd.cfg"), "-x", "-X",
		"-v", "null", "-s", "null", "-m", "null", "-b", "8bpp-optimized", "-I", "OpenGFX", "-g", save)
	// NewGRF files of the server are found through the working directory.
	p.cmd.Dir = s.cfg.OpenTTDDir
	p.cmd.Env = append(os.Environ(), "HOME="+p.dir, "OPENTTD_TILE_SOCKET="+socket, fmt.Sprintf("OPENTTD_TILE_WORKERS=%d", workers))
	var msg bytes.Buffer
	p.cmd.Stderr = &msg
	out, err := p.cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if p.stdin, err = p.cmd.StdinPipe(); err != nil {
		return nil, err
	}
	if err = p.cmd.Start(); err != nil {
		return nil, err
	}
	ready := make(chan bool, 1)
	go func() {
		ok, sc := false, bufio.NewScanner(out)
		for !ok && sc.Scan() {
			ok = sc.Text() == "ready"
		}
		ready <- ok
		io.Copy(io.Discard, out)
	}()
	select {
	case ok := <-ready:
		if !ok {
			p.cmd.Wait()
			close(p.gone)
			text := strings.TrimSpace(msg.String())
			return nil, fmt.Errorf("the map renderer ended: %s", text[max(0, len(text)-400):])
		}
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	go func() {
		p.cmd.Wait()
		close(p.gone)
		if text := strings.TrimSpace(msg.String()); strings.Contains(text, "rror") || strings.Contains(text, "corrupted") {
			log.Printf("map renderer: %s", text[max(0, len(text)-600):])
		}
	}()

	p.conns = make(chan net.Conn, workers)
	for i := 0; i < workers; i++ {
		c, err := net.Dial("unix", socket)
		if err != nil {
			return nil, err
		}
		p.conns <- c
	}
	if p.info, err = p.ask(ctx, "I"); err != nil {
		return nil, err
	}
	var size struct{ Width, Height int }
	if err = json.Unmarshal(p.info, &size); err != nil {
		return nil, err
	}
	p.width, p.height = size.Width, size.Height
	for p.levels = 1; pictureLen<<(p.levels-1) < max(p.width, p.height); p.levels++ {
	}
	m.progress("drawing")
	return p, p.drawOverview(ctx, workers)
}

func (p *mapPicture) close() {
	p.once.Do(func() {
		if p.stdin != nil {
			p.stdin.Close()
		}
		if p.cmd != nil && p.cmd.Process != nil {
			time.AfterFunc(3*time.Second, func() { p.cmd.Process.Kill() })
		}
		os.RemoveAll(p.dir)
	})
}

// ask sends one request to the renderer. A worker that crashes is replaced, so it is worth trying again.
func (p *mapPicture) ask(ctx context.Context, line string) (b []byte, err error) {
	for i := 0; i < 3; i++ {
		if b, err = p.askOnce(ctx, line); err == nil || ctx.Err() != nil || !p.alive() {
			break
		}
	}
	return b, err
}

func (p *mapPicture) askOnce(ctx context.Context, line string) ([]byte, error) {
	var c net.Conn
	select {
	case c = <-p.conns:
	case <-p.gone:
		return nil, errors.New("the map renderer has ended")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	broken := true
	defer func() {
		if broken {
			// Start over with a fresh connection, unless the renderer has ended.
			c.Close()
			if n, err := net.Dial("unix", filepath.Join(p.dir, "socket")); err == nil {
				c = n
			}
		}
		p.conns <- c
	}()
	c.SetDeadline(time.Now().Add(60 * time.Second))
	if _, err := io.WriteString(c, line+"\n"); err != nil {
		return nil, err
	}
	var n uint32
	if err := binary.Read(c, binary.LittleEndian, &n); err != nil {
		return nil, err
	}
	b := make([]byte, n)
	_, err := io.ReadFull(c, b)
	broken = err != nil
	return b, err
}

// alive reports whether detailed pictures can still be drawn.
func (p *mapPicture) alive() bool {
	select {
	case <-p.gone:
		return false
	default:
		return true
	}
}

// drawOverview draws the levels that show large parts of the map at once.
func (p *mapPicture) drawOverview(ctx context.Context, workers int) error {
	if p.levels <= gameLevels {
		return nil
	}
	cells := func(level int) (int, int) {
		n := pictureLen << level
		return (p.width + n - 1) / n, (p.height + n - 1) / n
	}
	type cell struct{ x, y int }
	raw := map[cell]*image.RGBA{}
	var mu sync.Mutex
	keep := func(level int, c cell, img *image.RGBA) error {
		var b bytes.Buffer
		if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 88}); err != nil {
			return err
		}
		mu.Lock()
		defer mu.Unlock()
		raw[c] = img
		p.overview[[3]int{level, c.x, c.y}] = b.Bytes()
		return nil
	}

	w, h := cells(gameLevels)
	jobs := make(chan cell)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		go func() {
			var err error
			for c := range jobs {
				if err != nil {
					continue
				}
				var b []byte
				if b, err = p.ask(ctx, fmt.Sprintf("H %d %d", c.x*pictureLen, c.y*pictureLen)); err != nil {
					if ctx.Err() == nil && p.alive() {
						// One part that cannot be drawn must not spoil the whole map.
						log.Printf("map: part %d,%d stays empty: %v", c.x, c.y, err)
						err = nil
					}
					continue
				}
				if len(b) != pictureLen*pictureLen*3 {
					err = errors.New("incomplete picture")
					continue
				}
				img := image.NewRGBA(image.Rect(0, 0, pictureLen, pictureLen))
				for i, o := 0, 0; i < len(b); i, o = i+3, o+4 {
					img.Pix[o], img.Pix[o+1], img.Pix[o+2], img.Pix[o+3] = b[i], b[i+1], b[i+2], 255
				}
				err = keep(gameLevels, c, img)
			}
			errs <- err
		}()
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			jobs <- cell{x, y}
		}
	}
	close(jobs)
	var failed error
	for i := 0; i < workers; i++ {
		if err := <-errs; err != nil {
			failed = err
		}
	}
	if failed != nil {
		return failed
	}
	for level := gameLevels + 1; level < p.levels; level++ {
		below := raw
		raw = map[cell]*image.RGBA{}
		w, h = cells(level)
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				img := image.NewRGBA(image.Rect(0, 0, pictureLen, pictureLen))
				for i := 3; i < len(img.Pix); i += 4 {
					img.Pix[i] = 255
				}
				for q := 0; q < 4; q++ {
					if src := below[cell{x*2 + q%2, y*2 + q/2}]; src != nil {
						halve(img, src, q%2*pictureLen/2, q/2*pictureLen/2)
					}
				}
				if err := keep(level, cell{x, y}, img); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func halve(dst, src *image.RGBA, left, top int) {
	for y := 0; y < pictureLen/2; y++ {
		o := dst.PixOffset(left, top+y)
		a, b := src.PixOffset(0, y*2), src.PixOffset(0, y*2+1)
		for x := 0; x < pictureLen/2; x, o, a, b = x+1, o+4, a+8, b+8 {
			for i := 0; i < 3; i++ {
				dst.Pix[o+i] = byte((int(src.Pix[a+i]) + int(src.Pix[a+4+i]) + int(src.Pix[b+i]) + int(src.Pix[b+4+i]) + 2) / 4)
			}
		}
	}
}

func (m *mapper) get(id string) *mapPicture {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lastUse = time.Now()
	if m.current == nil || m.current.id != id {
		return nil
	}
	return m.current
}

// getMap describes the newest map and starts a new one when it is missing or old.
func (s *server) getMap(w http.ResponseWriter, r *http.Request, _ *Admin) {
	m := &s.maps
	loads := s.game.snapshot().Game.Loads
	m.mu.Lock()
	m.lastUse = time.Now()
	p := m.current
	if p != nil && !p.alive() {
		p.close()
		p, m.current = nil, nil
	}
	old := p == nil || time.Since(p.taken) > mapFresh || p.loads != loads
	wanted := old && time.Now().After(m.retry)
	m.mu.Unlock()
	if wanted && s.game.connected() {
		m.build()
	}
	m.mu.Lock()
	out := map[string]any{"step": m.step, "failure": m.failure}
	m.mu.Unlock()
	if p != nil {
		out["map"] = map[string]any{"id": p.id, "time": p.taken.UTC(), "width": p.width, "height": p.height, "levels": p.levels, "size": pictureLen}
	}
	reply(w, out)
}

func (s *server) postMap(w http.ResponseWriter, r *http.Request, _ *Admin) {
	var in struct{}
	if !readJSON(w, r, &in) {
		return
	}
	if !s.game.connected() {
		fail(w, http.StatusServiceUnavailable, "offline")
		return
	}
	s.maps.build()
	reply(w, map[string]bool{"ok": true})
}

func (s *server) getMapInfo(w http.ResponseWriter, r *http.Request, _ *Admin) {
	p := s.maps.get(r.PathValue("id"))
	if p == nil {
		fail(w, http.StatusNotFound, "old_map")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Write(p.info)
}

func (s *server) getMapPicture(w http.ResponseWriter, r *http.Request, _ *Admin) {
	level, e1 := strconv.Atoi(r.PathValue("z"))
	x, e2 := strconv.Atoi(r.PathValue("x"))
	y, e3 := strconv.Atoi(r.PathValue("y"))
	p := s.maps.get(r.PathValue("id"))
	if p == nil || e1 != nil || e2 != nil || e3 != nil || level < 0 || level >= p.levels || x < 0 || y < 0 ||
		x*pictureLen<<level >= p.width || y*pictureLen<<level >= p.height {
		fail(w, http.StatusNotFound, "old_map")
		return
	}
	kind, b := "image/jpeg", p.overview[[3]int{level, x, y}]
	if level < gameLevels {
		var err error
		if b, err = p.ask(r.Context(), fmt.Sprintf("T %d %d %d", level, x*pictureLen, y*pictureLen)); err != nil || len(b) == 0 {
			fail(w, http.StatusBadGateway, "old_map")
			return
		}
		kind = "image/png"
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Cache-Control", "private, max-age=3600, immutable")
	w.Write(b)
}

func (s *server) getMapTile(w http.ResponseWriter, r *http.Request, _ *Admin) {
	x, e1 := strconv.Atoi(r.URL.Query().Get("x"))
	y, e2 := strconv.Atoi(r.URL.Query().Get("y"))
	p := s.maps.get(r.PathValue("id"))
	if p == nil || e1 != nil || e2 != nil {
		fail(w, http.StatusNotFound, "old_map")
		return
	}
	b, err := p.ask(r.Context(), fmt.Sprintf("Q %d %d", x, y))
	if err != nil {
		fail(w, http.StatusBadGateway, "old_map")
		return
	}
	reply(w, json.RawMessage(b))
}
