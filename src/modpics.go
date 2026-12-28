package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// The catalogue has no pictures of mods. They are drawn here from the mods themselves by the copy of
// OpenTTD that also draws the map, one mod at a time, and kept for good.

const (
	pictureAuto  = 3 << 20 // larger mods are downloaded for a picture only when somebody asks
	pictureQueue = 60
)

var modPictures = "/var/lib/OpenTTDAdmin/mods"

// noPicture ends the name of a file that marks a mod without anything to draw.
const noPicture = ".nopic"

var modKeyForm = regexp.MustCompile(`^[0-9A-F]{8}\|[0-9A-F]{32}$`)

type pictures struct {
	srv     *server
	mu      sync.Mutex
	queue   []string // the last one is the next one
	failed  map[string]time.Time
	working bool
	current string
	run     *pictureRun // the last or current run for the whole catalogue
	batch   []*catalogueItem
	bad     int // failures in a row
}

func picturePath(key, what string) string {
	return filepath.Join(modPictures, strings.Replace(key, "|", "-", 1)+what)
}

// state is yes, none, or empty when nobody has tried yet.
func (p *pictures) state(key string) string {
	if _, err := os.Stat(picturePath(key, "-s.png")); err == nil {
		return "yes"
	}
	if _, err := os.Stat(picturePath(key, noPicture)); err == nil {
		return "none"
	}
	return ""
}

func (s *server) getModPicture(w http.ResponseWriter, r *http.Request, _ *Admin) {
	q := r.URL.Query()
	key := q.Get("key")
	if !modKeyForm.MatchString(key) {
		fail(w, http.StatusBadRequest, "bad_request")
		return
	}
	p := &s.pictures
	switch p.state(key) {
	case "yes":
		what := "-s.png"
		if q.Get("large") == "1" {
			what = "-l.png"
		}
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
		w.Header().Set("Content-Type", "image/png")
		http.ServeFile(w, r, picturePath(key, what))
	case "none":
		w.WriteHeader(http.StatusNoContent)
	default:
		p.add(key, q.Get("force") == "1")
		w.WriteHeader(http.StatusAccepted)
	}
}

func (p *pictures) add(key string, force bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.current == key || !force && time.Since(p.failed[key]) < 10*time.Minute {
		return
	}
	p.queue = slices.DeleteFunc(p.queue, func(k string) bool { return k == key })
	p.queue = append(p.queue, key)
	if len(p.queue) > pictureQueue {
		p.queue = p.queue[1:]
	}
	p.begin()
}

func (p *pictures) begin() {
	if !p.working {
		p.working = true
		go p.work()
	}
}

func (p *pictures) wake() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.begin()
}

func (p *pictures) work() {
	for {
		p.mu.Lock()
		key, item := p.next()
		if key == "" {
			p.working, p.current = false, ""
			p.mu.Unlock()
			return
		}
		p.current = key
		p.mu.Unlock()
		if item != nil {
			p.change(func(r *pictureRun) { r.Name = item.Name })
		}
		err := p.draw(key)
		state := p.state(key)
		p.mu.Lock()
		p.current = ""
		if err != nil {
			log.Printf("picture of mod %s: %v", key, err)
			if p.failed == nil {
				p.failed = map[string]time.Time{}
			}
			p.failed[key] = time.Now()
			state = "failed" // for now, it is tried again later
		}
		p.mu.Unlock()
		p.srv.hub.broadcast("modpicture", map[string]string{"key": key, "state": state})
		if item != nil {
			p.drawn(item, state, err)
			time.Sleep(100 * time.Millisecond) // leave some time to the game and to the catalogue
		}
	}
}

func (p *pictures) draw(key string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	if err := os.MkdirAll(modPictures, 0700); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(modPictures, "tmp-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	grf := filepath.Join(dir, "newgrf")
	if err := os.Mkdir(grf, 0700); err != nil {
		return err
	}
	if found, err := p.drawMap(ctx, dir, key); found {
		return err
	}
	m := &p.srv.mods
	files, err := m.scan(ctx)
	if err != nil {
		return err
	}
	if i := slices.IndexFunc(files, func(f *modFile) bool { return f.key() == key }); i >= 0 {
		if err := os.Symlink(files[i].Path, filepath.Join(grf, filepath.Base(files[i].Path))); err != nil {
			return err
		}
	} else {
		m.mu.Lock()
		i := slices.IndexFunc(m.catalogue, func(c *catalogueItem) bool { return c.key() == key })
		var item *catalogueItem
		if i >= 0 {
			item = m.catalogue[i]
		}
		m.mu.Unlock()
		if item == nil {
			return codeError("mod_gone")
		}
		if err := roomFor(item.Size); err != nil {
			return err
		}
		from, err := fetchContent(ctx, item, grf)
		if err != nil {
			return err
		}
		keepReadme(key, from)
	}
	id, sum, _ := strings.Cut(key, "|")
	b, _ := json.Marshal([]gameMod{{ID: id, MD5: sum, Params: []uint32{}}})
	list := filepath.Join(dir, "list.json")
	if err := os.WriteFile(list, b, 0600); err != nil {
		return err
	}
	out := filepath.Join(dir, "out")
	c, stop := context.WithTimeout(ctx, 2*time.Minute)
	defer stop()
	env := []string{"OPENTTD_MOD_LIST=" + list, "OPENTTD_MOD_OUT=" + out}
	res, err := runModTool(c, p.srv.cfg, p.srv.client().renderer, dir, "32bpp-optimized", "preview", env...)
	if err != nil && ctx.Err() == nil { // the mod breaks the game, its pictures can still be taken from the file
		log.Printf("picture of mod %s: %v", key, err)
		again, end := context.WithTimeout(ctx, time.Minute)
		defer end()
		res, err = runModTool(again, p.srv.cfg, p.srv.client().renderer, dir, "32bpp-optimized", "preview", append(env, "OPENTTD_MOD_RAW=1")...)
	}
	if err != nil || res.Pictures == 0 {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			log.Printf("picture of mod %s: %v", key, err)
		}
		return os.WriteFile(picturePath(key, noPicture), nil, 0600)
	}
	if err := os.Rename(out+"-l.png", picturePath(key, "-l.png")); err != nil {
		return err
	}
	os.Remove(picturePath(key, noPicture))
	return os.Rename(out+"-s.png", picturePath(key, "-s.png"))
}

// tidy removes what an interrupted run has left.
func (p *pictures) tidy() {
	// Up to 1.11.0 mods were drawn without their default settings, so many looked empty. Try them again.
	if l, err := filepath.Glob(filepath.Join(modPictures, "*.none")); err == nil {
		for _, f := range l {
			os.Remove(f)
		}
	}
	if l, err := filepath.Glob(filepath.Join(modPictures, "tmp-*")); err == nil {
		for _, d := range l {
			os.RemoveAll(d)
		}
	}
}
