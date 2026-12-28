package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Mods are NewGRF files. A separate copy of OpenTTD, the one that draws the map, describes the files
// and tries every list before the game server gets it, so a broken mod cannot end the server.

const (
	beforeMods = "before-mods"       // the game as it was before its mods were changed
	modsSlot   = "OpenTTDAdmin-mods" // working copy
	maxMods    = 255                 // limit of the game
	modsOption = "mods_new"          // mods of new maps
	modsPaused = "mods_paused"       // the game waits for a change of its mods
	modParams  = "mods_params"       // settings of mods that are switched off
	modUpload  = 250 << 20
)

// modFile describes one NewGRF file on the server.
type modFile struct {
	ID         string          `json:"id"`
	MD5        string          `json:"md5"`
	File       string          `json:"file"`
	Name       string          `json:"name"`
	Version    uint32          `json:"version"`
	MinVersion uint32          `json:"minVersion"`
	Text       string          `json:"text"`
	URL        string          `json:"url"`
	Params     []uint32        `json:"params"`
	ParamCount int             `json:"paramCount"`
	Settings   json.RawMessage `json:"settings"`
	Bad        bool            `json:"bad"`
	Errors     []string        `json:"errors"`
	Path       string          `json:"path"` // of the file or of the package it is in
	At         int64           `json:"at"`
	Size       int64           `json:"size"`
	Removable  bool            `json:"removable"`
}

func (f *modFile) key() string { return f.ID + "|" + f.MD5 }

// gameMod is a mod in a list, in the order in which the game uses them.
type gameMod struct {
	ID      string   `json:"id"`
	MD5     string   `json:"md5"`
	Name    string   `json:"name"`
	File    string   `json:"file,omitempty"`
	Params  []uint32 `json:"params"`
	Errors  []string `json:"errors,omitempty"`
	Bad     bool     `json:"bad,omitempty"`
	Missing bool     `json:"missing,omitempty"`
}

func (m *gameMod) key() string { return m.ID + "|" + m.MD5 }

type modResult struct {
	Error    string                    `json:"error"`
	Detail   string                    `json:"detail"`
	Files    []*modFile                `json:"files"`
	Mods     []gameMod                 `json:"mods"`
	Uses     map[string]map[string]int `json:"uses"`
	Pictures int                       `json:"pictures"`
	AI       []*scriptInfo             `json:"ai"`
	GS       []*scriptInfo             `json:"gs"`
	Scripts  *runningScripts           `json:"scripts"`
	Map      *mapInfo                  `json:"map"`
}

type modJob struct {
	State  string    `json:"state"` // a step, done or failed
	Error  string    `json:"error,omitempty"`
	Detail string    `json:"detail,omitempty"`
	Back   bool      `json:"back,omitempty"` // the previous game runs again
	Time   time.Time `json:"time"`
}

type mods struct {
	srv *server

	scanning sync.Mutex
	mu       sync.Mutex
	stamp    string // of the files that were described
	files    []*modFile
	official map[string]bool // files that the catalogue knows, by key

	reading sync.Mutex
	running *modResult // of the game with this number of loads
	loads   int

	listing   sync.Mutex
	catalogue []*catalogueItem
	listed    time.Time
	listedFor string // version of the game

	asking bool
	load   *modLoad
	job    *modJob
	busy   bool // a job, a download or a new map is under way
}

func (m *mods) dirs() [2]string {
	d := m.srv.cfg.OpenTTDDir
	return [2]string{filepath.Join(d, "newgrf"), filepath.Join(d, "content_download", "newgrf")}
}

// linkContent lets a separate copy of the game with its settings in dir find the mods of the server.
// Such a copy looks for them only next to its settings.
func linkContent(cfg *Config, dir string, more ...string) {
	for _, d := range append(more, "newgrf", "content_download") {
		if from := filepath.Join(cfg.OpenTTDDir, d); isDir(from) {
			os.Symlink(from, filepath.Join(dir, d))
		}
	}
}

func isFile(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}

func isDir(p string) bool {
	i, err := os.Stat(p)
	return err == nil && i.IsDir()
}

// tool runs one job of renderer/modtool.cpp with the mods of the server.
func (m *mods) tool(ctx context.Context, job string, env ...string) (*modResult, error) {
	cfg := m.srv.cfg
	dir, err := os.MkdirTemp("", "openttdadmin-mods-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	linkContent(cfg, dir, "ai", "game") // scripts keep their data in the saved game
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	res, err := runModTool(ctx, cfg, m.srv.client().renderer, dir, "8bpp-optimized", job, env...)
	if res != nil {
		for _, f := range res.Files {
			if r, err := filepath.Rel(dir, f.Path); err == nil && filepath.IsLocal(r) {
				f.Path = filepath.Join(cfg.OpenTTDDir, r)
			}
		}
		for _, f := range append(slices.Clone(res.AI), res.GS...) {
			if r, err := filepath.Rel(dir, f.Path); err == nil && filepath.IsLocal(r) {
				f.Path = filepath.Join(cfg.OpenTTDDir, r)
			}
		}
	}
	return res, err
}

// runModTool starts a separate copy of the game that sees only the mods in dir.
func runModTool(ctx context.Context, cfg *Config, renderer, dir, blitter, job string, env ...string) (*modResult, error) {
	if err := os.WriteFile(filepath.Join(dir, "openttd.cfg"), []byte("[misc]\ngraphicsset = OpenGFX\nlanguage = english.lng\n[gui]\nautosave_on_exit = false\n"), 0600); err != nil {
		return nil, err
	}
	c := exec.CommandContext(ctx, filepath.Join(renderer, "openttd"), "-c", filepath.Join(dir, "openttd.cfg"), "-x", "-X",
		"-v", "null", "-s", "null", "-m", "null", "-b", blitter, "-I", "OpenGFX")
	c.Dir = cfg.OpenTTDDir
	c.Env = append(os.Environ(), "HOME="+dir, "OPENTTD_MOD_JOB="+job)
	c.Env = append(c.Env, env...)
	var out, msg bytes.Buffer
	c.Stdout, c.Stderr = &out, &msg
	if err := c.Start(); err != nil {
		return nil, err
	}
	syscall.Setpriority(syscall.PRIO_PROCESS, c.Process.Pid, 10)
	err := c.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var res modResult
	i := bytes.LastIndex(bytes.TrimSpace(out.Bytes()), []byte("\n"))
	if e := json.Unmarshal(out.Bytes()[i+1:], &res); err != nil || e != nil {
		text := strings.TrimSpace(msg.String())
		log.Printf("mods: %s ended: %v %s", job, err, text)
		return nil, detailError{"mods_crash", text[max(0, len(text)-600):]}
	}
	for i := range res.Mods {
		if res.Mods[i].Params == nil {
			res.Mods[i].Params = []uint32{}
		}
	}
	if res.Error != "" {
		return &res, detailError{"mods_" + res.Error, res.Detail}
	}
	return &res, nil
}

// detailError is a known problem with a text of the game about it.
type detailError struct{ code, detail string }

func (e detailError) Error() string { return strings.TrimSpace(e.code + " " + e.detail) }

func (m *mods) stampNow() string {
	var b strings.Builder
	for _, d := range m.dirs() {
		filepath.WalkDir(d, func(p string, e fs.DirEntry, err error) error {
			if err == nil && !e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
				if i, err := os.Stat(p); err == nil {
					fmt.Fprintln(&b, p, i.Size(), i.ModTime().UnixNano())
				}
			}
			return nil
		})
	}
	return b.String()
}

// scan returns the description of all mods on the server and reads them again only after a change.
func (m *mods) scan(ctx context.Context) ([]*modFile, error) {
	m.scanning.Lock()
	defer m.scanning.Unlock()
	now := m.stampNow()
	m.mu.Lock()
	same, files := now == m.stamp, m.files
	m.mu.Unlock()
	if same {
		return files, nil
	}
	files = []*modFile{}
	if now != "" {
		r, err := m.tool(ctx, "scan")
		if err != nil {
			return nil, err
		}
		for _, f := range r.Files {
			if i, err := os.Stat(f.Path); err == nil && f.At == 0 && f.Size == 0 {
				f.Size = i.Size()
			}
			f.Removable = m.removable(f.Path)
			files = append(files, f)
		}
		slices.SortStableFunc(files, func(a, b *modFile) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	}
	m.mu.Lock()
	m.stamp, m.files = now, files
	m.mu.Unlock()
	return files, nil
}

func (m *mods) removable(p string) bool {
	for _, d := range m.dirs() {
		if r, err := filepath.Rel(d, p); err == nil && filepath.IsLocal(r) && r != "." {
			return true
		}
	}
	return false
}

// activeMods asks the game server for the IDs and checksums of its mods, as a player's game does.
func activeMods(ctx context.Context, addr string) ([]gameMod, error) {
	d := net.Dialer{Timeout: 5 * time.Second}
	c, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, errOffline
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := c.Write([]byte{3, 0, 7}); err != nil {
		return nil, err
	}
	s := &contentServer{c, bufio.NewReader(c)}
	for {
		t, r, err := s.answer(10 * time.Second)
		if err != nil {
			return nil, err
		}
		if t != 6 {
			continue
		}
		v := r.u8()
		if v < 6 || v > 7 {
			return nil, fmt.Errorf("unknown game information %d", v)
		}
		if v >= 7 {
			r.i64()
		}
		named := r.u8() == 1
		r.u32()
		r.str()
		out := make([]gameMod, r.u8())
		for i := range out {
			out[i] = gameMod{ID: strings.ToUpper(hex.EncodeToString(swapped(r.take(4)))), MD5: strings.ToUpper(hex.EncodeToString(r.take(16))), Params: []uint32{}}
			if named {
				out[i].Name = r.str()
			}
		}
		r.take(4 + 4 + 3) // dates and numbers of companies and clients
		r.str()           // name of the server
		if major, _, _ := strings.Cut(r.str(), "."); len(major) < 3 {
			if n, err := strconv.Atoi(major); err == nil && n < 16 { // older versions send IDs in the order of files
				for i := range out {
					id, _ := hex.DecodeString(out[i].ID)
					out[i].ID = strings.ToUpper(hex.EncodeToString(swapped(id)))
				}
			}
		}
		if r.bad {
			return nil, errors.New("bad game information")
		}
		return out, nil
	}
}

// current returns the mods of the running game with their parameters and what uses them.
func (m *mods) current(ctx context.Context) (*modResult, error) {
	m.reading.Lock()
	defer m.reading.Unlock()
	g := m.srv.game.snapshot().Game
	if !g.Connected {
		return nil, errOffline
	}
	if m.running != nil && m.loads == g.Loads {
		return m.running, nil
	}
	list, err := activeMods(ctx, m.srv.cfg.GameAddr)
	if err != nil {
		return nil, err
	}
	r := &modResult{Mods: list}
	if len(list) > 0 {
		// Only a saved game has the parameters.
		save, err := m.srv.saveAs(ctx, modsSlot)
		if err != nil {
			return nil, err
		}
		defer os.Remove(save)
		if r, err = m.tool(ctx, "read", "OPENTTD_MOD_SAVE="+save); err != nil && (r == nil || r.Error != "load" || len(r.Mods) == 0) {
			return nil, err
		}
		r.Files = nil
	}
	m.running, m.loads = r, g.Loads
	return r, nil
}

/* ---- mods of new maps ---- */

var modLine = regexp.MustCompile(`^([0-9A-Fa-f]{8})\|([0-9A-Fa-f]{32})\|(.*?)\s*=\s*(.*)$`)

// configMods reads the list that the server started with.
func configMods(b []byte) []gameMod {
	out, in := []gameMod{}, false
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "[") {
			in = l == "[newgrf]"
			continue
		}
		if g := modLine.FindStringSubmatch(l); in && g != nil {
			mod := gameMod{ID: strings.ToUpper(g[1]), MD5: strings.ToUpper(g[2]), File: strings.Trim(g[3], `"`), Params: []uint32{}}
			for _, p := range strings.Fields(strings.Trim(g[4], `"`)) {
				n, _ := strconv.ParseUint(p, 10, 32)
				mod.Params = append(mod.Params, uint32(n))
			}
			mod.Name = mod.File
			out = append(out, mod)
		}
	}
	return out
}

// withMods replaces the list in the configuration file of the game.
func withMods(b []byte, list []gameMod) []byte {
	var out []string
	in, done := false, false
	write := func() {
		done = true
		for _, m := range list {
			p := make([]string, len(m.Params))
			for i, v := range m.Params {
				p[i] = strconv.FormatUint(uint64(v), 10)
			}
			out = append(out, fmt.Sprintf("%s|%s|%s = %s", m.ID, m.MD5, m.File, strings.Join(p, " ")))
		}
		out = append(out, "")
	}
	for _, l := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
		if t := strings.TrimSpace(l); strings.HasPrefix(t, "[") {
			if in = t == "[newgrf]"; in {
				out = append(out, l)
				write()
				continue
			}
		}
		if !in {
			out = append(out, l)
		}
	}
	if !done {
		out = append(out, "", "[newgrf]")
		write()
	}
	return []byte(strings.TrimRight(strings.Join(out, "\n"), "\n") + "\n")
}

// wanted returns the mods for new maps. chosen is false if nobody has changed them here yet.
func (m *mods) wanted() (list []gameMod, chosen bool, err error) {
	v, err := m.srv.db.option(modsOption)
	if err != nil {
		return nil, false, err
	}
	if v != "" {
		err = json.Unmarshal([]byte(v), &list)
		return list, true, err
	}
	b, err := os.ReadFile(filepath.Join(m.srv.cfg.OpenTTDDir, "openttd.cfg"))
	if err != nil {
		return []gameMod{}, false, nil
	}
	return configMods(b), false, nil
}

// known checks a list from the browser and fills in what belongs to the files.
//
// A mod without settings gets the defaults of the mod, because the game would take zeros. fresh does it also for
// an empty list of settings, which must stay as it is in a running game.
func (m *mods) known(ctx context.Context, list []gameMod, fresh bool) ([]gameMod, error) {
	files, err := m.scan(ctx)
	if err != nil {
		return nil, err
	}
	if len(list) > maxMods {
		return nil, codeError("mods_many")
	}
	kept := map[string][]uint32{}
	m.srv.db.jsonOption(modParams, &kept)
	out, seen := []gameMod{}, map[string]bool{}
	for _, w := range list {
		i := slices.IndexFunc(files, func(f *modFile) bool { return f.key() == strings.ToUpper(w.key()) })
		if i < 0 {
			return nil, detailError{"mods_missing", cleanText(w.Name)}
		}
		f := files[i]
		if seen[f.ID] {
			return nil, detailError{"mods_twice", f.Name}
		}
		seen[f.ID] = true
		if len(w.Params) > 128 {
			return nil, codeError("bad_value")
		}
		w.Params = startParams(w.Params, kept[f.ID], f.Params, fresh)
		out = append(out, gameMod{ID: f.ID, MD5: f.MD5, Name: f.Name, File: f.File, Params: w.Params})
	}
	return out, nil
}

func startParams(now, kept, defaults []uint32, fresh bool) []uint32 {
	if len(now) > 0 || now != nil && !fresh {
		return now
	}
	if len(kept) > 0 {
		return kept
	}
	return defaults
}

func writeList(list []gameMod) (string, error) {
	f, err := os.CreateTemp("", "openttdadmin-list-")
	if err != nil {
		return "", err
	}
	defer f.Close()
	return f.Name(), json.NewEncoder(f).Encode(list)
}

// try starts a small new map with a list and returns what the mods said.
func (m *mods) try(ctx context.Context, list []gameMod) (*modResult, error) {
	if len(list) == 0 {
		return &modResult{Mods: []gameMod{}}, nil
	}
	p, err := writeList(list)
	if err != nil {
		return nil, err
	}
	defer os.Remove(p)
	climate := map[string]string{"arctic": "1", "tropic": "2", "toyland": "3"}[m.srv.newGameSettings()["game_creation.landscape"]]
	if climate == "" {
		climate = "0"
	}
	return m.tool(ctx, "new", "OPENTTD_MOD_LIST="+p, "OPENTTD_MOD_CLIMATE="+climate)
}

// prepareNew gives the game server the mods and scripts for the map that it is about to make. The server reads
// its configuration file again only then, so everything it has in memory is written there first.
func (m *mods) prepareNew(ctx context.Context) error {
	list, chosen, err := m.wanted()
	scripts := m.srv.addons.next()
	if err != nil || !chosen && !scripts.Chosen {
		return err
	}
	if chosen {
		if list, err = m.known(ctx, list, true); err != nil {
			return err
		}
	}
	g := m.srv.game
	for _, c := range []string{"rescan_newgrf", "rescan_ai", "rescan_game", "saveconfig"} {
		if _, err := g.rcon(ctx, c); err != nil {
			return err
		}
	}
	p := filepath.Join(m.srv.cfg.OpenTTDDir, "openttd.cfg")
	b, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	mode := fs.FileMode(0600)
	if i, err := os.Stat(p); err == nil {
		mode = i.Mode().Perm()
	}
	if chosen {
		b = withMods(b, list)
	}
	if scripts.Chosen {
		b = scripts.write(b)
	}
	if err := writeFile(p, bytes.NewReader(b)); err != nil {
		return err
	}
	os.Chmod(p, mode)
	// The file still has the old value of this setting, so reading it also switches it back.
	out, err := g.rcon(ctx, "setting network.reload_cfg 1")
	if t := strings.Join(out, "\n"); err == nil && errorLine.MatchString(t) {
		err = refused(t)
	}
	return err
}

/* ---- mods of the running game ---- */

func (m *mods) step(state string) {
	m.mu.Lock()
	m.job = &modJob{State: state, Time: time.Now().UTC()}
	m.mu.Unlock()
	m.srv.hub.broadcast("mods", nil)
}

// begin reserves the mods for one task at a time.
func (m *mods) begin() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.busy {
		return false
	}
	m.busy = true
	return true
}

func (m *mods) end() {
	m.mu.Lock()
	m.busy = false
	m.mu.Unlock()
}

// change gives the running game another list of mods. The game stands still meanwhile, so that
// nobody loses what was built.
func (m *mods) change(ctx context.Context, list []gameMod) {
	g := m.srv.game
	before := g.snapshot().Game
	j := &modJob{State: "done"}
	fail := func(err error) {
		log.Printf("mods: %v", err)
		var d detailError
		var c codeError
		j.State = "failed"
		switch {
		case errors.As(err, &d):
			j.Error, j.Detail = d.code, d.detail
		case errors.As(err, &c):
			j.Error = string(c)
		default:
			j.Error, j.Detail = "internal", err.Error()
		}
	}
	if !before.Paused {
		m.srv.db.setOption(modsPaused, "1")
		if _, err := g.rcon(ctx, "pause"); err != nil {
			fail(err)
		}
	}
	if j.State == "done" {
		loaded, err := m.exchange(ctx, before, list)
		if err != nil {
			fail(err)
			if loaded {
				m.step("back")
				if e := m.goBack(ctx, before); e != nil {
					j.Error, j.Detail = "mods_back", e.Error()
				} else {
					j.Back = true
				}
			}
		}
	}
	if !before.Paused {
		m.resume(ctx)
	}
	j.Time = time.Now().UTC()
	m.mu.Lock()
	m.job, m.busy = j, false
	m.mu.Unlock()
	m.srv.hub.broadcast("mods", nil)
}

func (m *mods) resume(ctx context.Context) {
	for range 60 {
		if _, err := m.srv.game.rcon(ctx, "unpause"); err == nil {
			m.srv.db.setOption(modsPaused, "")
			return
		}
		time.Sleep(3 * time.Second)
	}
}

// recover lets the game go on if this service ended in the middle of a change.
func (m *mods) recover(ctx context.Context) {
	if v, _ := m.srv.db.option(modsPaused); v == "" || !m.begin() {
		return
	}
	defer m.end()
	log.Printf("mods: a change was interrupted, the game goes on")
	m.resume(ctx)
}

// exchange returns true if the game server already has the changed game.
func (m *mods) exchange(ctx context.Context, before GameInfo, list []gameMod) (bool, error) {
	s := m.srv
	m.step("save")
	from, err := s.saveAs(ctx, beforeMods)
	if err != nil {
		return false, err
	}
	want, err := writeList(list)
	if err != nil {
		return false, err
	}
	defer os.Remove(want)
	to := filepath.Join(s.saveDir(false), modsSlot+".sav")
	defer os.Remove(to)
	m.step("change")
	r, err := m.tool(ctx, "change", "OPENTTD_MOD_SAVE="+from, "OPENTTD_MOD_LIST="+want, "OPENTTD_MOD_OUT="+to)
	if err == nil {
		err = accepted(r, list)
	}
	if err != nil {
		return false, err
	}
	m.step("test")
	if r, err = m.tool(ctx, "test", "OPENTTD_MOD_SAVE="+to); err == nil {
		err = accepted(r, list)
	}
	if err != nil {
		return false, err
	}
	m.step("load")
	if _, err := s.game.rcon(ctx, "rescan_newgrf"); err != nil {
		return false, err
	}
	if err := copyFile(to, filepath.Join(s.saveDir(false), loadSlot+".sav")); err != nil {
		return false, err
	}
	loads := s.game.snapshot().Game.Loads
	if err := s.loadFromSlot(ctx); err != nil {
		return true, err
	}
	if err := m.waitGame(ctx, loads, before.Seed); err != nil {
		return true, err
	}
	m.step("watch")
	have, err := activeMods(ctx, s.cfg.GameAddr)
	if err != nil {
		return true, err
	}
	if !slices.EqualFunc(have, list, func(a, b gameMod) bool { return a.key() == b.key() }) {
		return true, codeError("mods_other")
	}
	// The game has to run with them for a while.
	loads = s.game.snapshot().Game.Loads
	if _, err := s.game.rcon(ctx, "unpause"); err != nil {
		return true, err
	}
	for range 15 {
		time.Sleep(time.Second)
		if g := s.game.snapshot().Game; !g.Connected || g.Loads != loads {
			return true, codeError("mods_ended")
		}
	}
	if before.Paused {
		s.game.rcon(ctx, "pause")
	}
	return true, nil
}

// accepted looks for mods that switched themselves off.
func accepted(r *modResult, list []gameMod) error {
	for _, x := range r.Mods {
		if x.Bad {
			return detailError{"mods_refused", x.Name + ": " + strings.Join(x.Errors, " ")}
		}
	}
	if len(r.Mods) != len(list) {
		return codeError("mods_other")
	}
	return nil
}

func (m *mods) waitGame(ctx context.Context, loads int, seed uint32) error {
	for end := time.Now().Add(4 * time.Minute); time.Now().Before(end) && ctx.Err() == nil; time.Sleep(500 * time.Millisecond) {
		if g := m.srv.game.snapshot().Game; g.Connected && g.Loads > loads {
			if g.Seed == seed {
				return nil
			}
			time.Sleep(5 * time.Second)
			if g := m.srv.game.snapshot().Game; g.Connected && g.Seed != seed {
				return codeError("mods_ended")
			}
		}
	}
	return codeError("mods_ended")
}

// goBack loads the game as it was before, also after the server has crashed and started again.
func (m *mods) goBack(ctx context.Context, before GameInfo) error {
	s := m.srv
	var err error
	for range 3 {
		for i := 0; i < 90 && !s.game.snapshot().Game.Connected; i++ {
			time.Sleep(time.Second)
		}
		time.Sleep(3 * time.Second)
		if err = copyFile(filepath.Join(s.saveDir(false), beforeMods+".sav"), filepath.Join(s.saveDir(false), loadSlot+".sav")); err != nil {
			return err
		}
		loads := s.game.snapshot().Game.Loads
		if err = s.loadFromSlot(ctx); err != nil {
			continue
		}
		if err = m.waitGame(ctx, loads, before.Seed); err == nil {
			return nil
		}
	}
	return err
}

/* ---- files for the live game ---- */

// content returns the bytes of one mod.
func (f *modFile) content() (io.ReadCloser, error) {
	o, err := os.Open(f.Path)
	if err != nil || !strings.EqualFold(filepath.Ext(f.Path), ".tar") {
		return o, err
	}
	return struct {
		io.Reader
		io.Closer
	}{io.NewSectionReader(o, f.At, f.Size), o}, nil
}
