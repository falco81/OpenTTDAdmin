package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"
)

// Drawing pictures of all mods in the catalogue at once, by hand or by a plan. A picture belongs to one version
// of a mod, so a new version counts as a mod without a picture.

const (
	picturesOption = "pictures_options"
	picturesResume = "pictures_running"
	picturesLast   = "pictures_last"
	picturesGiveUp = 15 // failures in a row
)

// pictureLimits are sizes of mods in MB that can be chosen, 0 is no limit.
var pictureLimits = []int{3, 20, 100, 0}

type pictureOptions struct {
	Limit int      `json:"limit"` // MB
	Again bool     `json:"again"` // also mods from which nothing could be drawn
	What  []string `json:"what"`  // newgrf, scenario, heightmap
}

var pictureKinds = []string{"newgrf", "scenario", "heightmap"}

func (o *pictureOptions) valid() bool {
	return slices.Contains(pictureLimits, o.Limit) && len(o.What) > 0 && len(o.What) <= len(pictureKinds) &&
		!slices.ContainsFunc(o.What, func(k string) bool { return !slices.Contains(pictureKinds, k) })
}

// pictureList returns everything of one kind that the catalogue has.
func (s *server) pictureList(ctx context.Context, kind string, again bool) ([]*catalogueItem, error) {
	if kind == "newgrf" {
		return s.mods.list(ctx, again)
	}
	l, err := s.addons.list(ctx, kind, again)
	if err != nil {
		return nil, err
	}
	return l.items, nil
}

// pictureRun is the state of one run. The page shows it as a progress bar.
type pictureRun struct {
	State  string    `json:"state"` // list, draw, done, stopped or failed
	Auto   bool      `json:"auto"`
	Start  time.Time `json:"start"`
	End    time.Time `json:"end"`
	Done   int       `json:"done"`
	Whole  int       `json:"whole"`
	Bytes  uint64    `json:"bytes"` // of mods that are done
	Total  uint64    `json:"total"`
	Made   int       `json:"made"`
	None   int       `json:"none"`
	Failed int       `json:"failed"`
	Name   string    `json:"name"`
	Error  string    `json:"error,omitempty"`
	Detail string    `json:"detail,omitempty"`
}

func (r *pictureRun) active() bool { return r != nil && (r.State == "list" || r.State == "draw") }

func (s *store) pictureOptions() pictureOptions {
	o := pictureOptions{Limit: 3}
	if s.jsonOption(picturesOption, &o); len(o.What) == 0 {
		o.What = pictureKinds
	}
	return o
}

// pictureFiles lists keys of mods that have a picture (true) or cannot have one (false).
func pictureFiles() map[string]bool {
	out := map[string]bool{}
	list, _ := os.ReadDir(modPictures)
	for _, f := range list {
		key, ok := strings.CutSuffix(f.Name(), "-s.png")
		if !ok {
			if key, ok = strings.CutSuffix(f.Name(), noPicture); !ok {
				continue
			}
		}
		key = strings.Replace(key, "-", "|", 1)
		if modKeyForm.MatchString(key) {
			out[key] = out[key] || strings.HasSuffix(f.Name(), ".png")
		}
	}
	return out
}

// missingPictures picks mods to draw, the smallest first, so that most pictures are ready soon.
func missingPictures(list []*catalogueItem, have map[string]bool, o pictureOptions) []*catalogueItem {
	var out []*catalogueItem
	for _, c := range list {
		drawn, tried := have[c.key()]
		if !drawn && (!tried || o.Again) && (o.Limit == 0 || int64(c.Size) <= int64(o.Limit)<<20) {
			out = append(out, c)
		}
	}
	slices.SortStableFunc(out, func(a, b *catalogueItem) int { return int(int64(a.Size) - int64(b.Size)) })
	return out
}

func (s *server) getModPictures(w http.ResponseWriter, r *http.Request, _ *Admin) {
	type group struct {
		Limit int    `json:"limit"`
		Count int    `json:"count"`
		Bytes uint64 `json:"bytes"`
	}
	type part struct {
		All     int     `json:"all"`
		Drawn   int     `json:"drawn"`
		None    int     `json:"none"`
		Missing []group `json:"missing"`
		Again   []group `json:"again"`
	}
	have, o := pictureFiles(), s.db.pictureOptions()
	count := func(list []*catalogueItem, again bool) (out []group) {
		for _, l := range pictureLimits {
			g := group{Limit: l}
			for _, c := range missingPictures(list, have, pictureOptions{Limit: l, Again: again}) {
				g.Count++
				g.Bytes += uint64(c.Size)
			}
			out = append(out, g)
		}
		return out
	}
	parts := map[string]part{}
	for _, kind := range pictureKinds {
		list, err := s.pictureList(r.Context(), kind, false)
		if err != nil {
			modFail(w, err)
			return
		}
		x := part{All: len(list), Missing: count(list, false), Again: count(list, true)}
		for _, c := range list {
			if d, tried := have[c.key()]; d {
				x.Drawn++
			} else if tried {
				x.None++
			}
		}
		parts[kind] = x
	}
	reply(w, map[string]any{"parts": parts, "options": o, "run": s.pictures.progress()})
}

func (p *pictures) progress() *pictureRun {
	p.mu.Lock()
	run := p.run
	p.mu.Unlock()
	if run == nil {
		last := &pictureRun{}
		if p.srv.db.jsonOption(picturesLast, last); last.State == "" {
			return nil
		}
		return last
	}
	return run
}

func (s *server) postModPictures(w http.ResponseWriter, r *http.Request, a *Admin) {
	var in struct {
		Action string
		pictureOptions
	}
	if !readJSON(w, r, &in) {
		return
	}
	switch in.Action {
	case "options", "start":
		if !in.pictureOptions.valid() {
			fail(w, http.StatusBadRequest, "bad_request")
			return
		}
		if err := s.db.setJSONOption(picturesOption, in.pictureOptions); err != nil {
			oops(w, err)
			return
		}
		if in.Action == "options" {
			break
		}
		if !s.pictures.start(in.pictureOptions, false) {
			fail(w, http.StatusConflict, "pictures_busy")
			return
		}
		s.log(a, "mods_pictures", "")
	case "stop":
		s.pictures.stop()
	default:
		fail(w, http.StatusBadRequest, "bad_request")
		return
	}
	reply(w, map[string]bool{"ok": true})
}

// change replaces the state of the run and tells the pages about it. p.mu must be free.
func (p *pictures) change(f func(*pictureRun)) {
	p.mu.Lock()
	if p.run == nil {
		p.mu.Unlock()
		return
	}
	run := *p.run
	f(&run)
	p.run = &run
	p.mu.Unlock()
	p.srv.hub.broadcast("modpictures", run)
}

// start begins a run. It goes on after a restart of the service.
func (p *pictures) start(o pictureOptions, auto bool) bool {
	p.mu.Lock()
	if p.run.active() {
		p.mu.Unlock()
		return false
	}
	p.run, p.batch = &pictureRun{State: "list", Auto: auto, Start: time.Now().UTC()}, nil
	run := p.run
	p.mu.Unlock()
	p.srv.db.setJSONOption(picturesResume, map[string]any{"limit": o.Limit, "what": o.What, "auto": auto, "on": true})
	p.srv.hub.broadcast("modpictures", run)
	go func() {
		list := []*catalogueItem{}
		for _, kind := range o.What {
			l, err := p.srv.pictureList(context.Background(), kind, true)
			if err != nil {
				p.finish("failed", err)
				return
			}
			list = append(list, l...)
		}
		todo := missingPictures(list, pictureFiles(), o)
		p.change(func(r *pictureRun) {
			if r.State != "list" { // stopped meanwhile
				return
			}
			r.State, r.Whole = "draw", len(todo)
			for _, c := range todo {
				r.Total += uint64(c.Size)
			}
			p.batch, p.bad = todo, 0
		})
		if len(todo) == 0 {
			p.finish("done", nil)
			return
		}
		p.wake()
	}()
	return true
}

func (p *pictures) stop() { p.finish("stopped", nil) }

func (p *pictures) finish(state string, err error) {
	p.mu.Lock()
	active := p.run.active()
	p.batch = nil
	p.mu.Unlock()
	if !active {
		return
	}
	p.change(func(r *pictureRun) {
		r.State, r.End, r.Name = state, time.Now().UTC(), ""
		if err != nil {
			r.Error, r.Detail = "pictures_failed", err.Error()
			var d detailError
			if errors.As(err, &d) {
				r.Error, r.Detail = d.code, d.detail
			}
		}
	})
	if e := p.srv.db.setJSONOption(picturesLast, p.progress()); e != nil {
		log.Printf("pictures of mods: %v", e)
	}
	p.srv.db.setOption(picturesResume, "")
	if state == "done" {
		p.clean()
	}
	r := p.progress()
	log.Printf("pictures of mods: %s, %d drawn, %d without anything to draw, %d failed", state, r.Made, r.None, r.Failed)
}

// next takes the next mod: first what somebody looks at, then the run.
func (p *pictures) next() (key string, item *catalogueItem) {
	if n := len(p.queue); n > 0 {
		key, p.queue = p.queue[n-1], p.queue[:n-1]
		return key, nil
	}
	if len(p.batch) > 0 {
		item, p.batch = p.batch[0], p.batch[1:]
		return item.key(), item
	}
	return "", nil
}

// drawn counts a finished mod of the run.
func (p *pictures) drawn(item *catalogueItem, state string, err error) {
	last, giveUp := false, false
	p.change(func(r *pictureRun) {
		if r.State != "draw" {
			return
		}
		r.Done++
		r.Bytes += uint64(item.Size)
		switch state {
		case "yes":
			r.Made++
			p.bad = 0
		case "none":
			r.None++
			p.bad = 0
		default:
			r.Failed++
			p.bad++
		}
		last, giveUp = len(p.batch) == 0, p.bad >= picturesGiveUp
	})
	if giveUp {
		p.finish("failed", err)
	} else if last {
		p.finish("done", nil)
	}
}

// roomFor makes sure that pictures never fill the disk.
func roomFor(size uint32) error {
	var st syscall.Statfs_t
	if err := syscall.Statfs(modPictures, &st); err == nil && st.Bavail*uint64(st.Bsize) < uint64(size)*4+(300<<20) {
		return detailError{"pictures_space", ""}
	}
	return nil
}

// clean removes pictures of versions that are neither in the catalogue nor on the server.
func (p *pictures) clean() {
	m := &p.srv.mods
	files, err := m.scan(context.Background())
	if err != nil {
		return
	}
	keep := map[string]bool{}
	for _, f := range files {
		keep[f.key()] = true
	}
	m.mu.Lock()
	for _, c := range m.catalogue {
		keep[c.key()] = true
	}
	n := len(m.catalogue)
	m.mu.Unlock()
	if n == 0 {
		return
	}
	maps, err := p.srv.addons.files(context.Background())
	if err != nil {
		return
	}
	for _, f := range maps {
		keep[f.key()] = true
	}
	for _, kind := range []string{"scenario", "heightmap"} {
		l, err := p.srv.addons.list(context.Background(), kind, false)
		if err != nil || len(l.items) == 0 {
			return
		}
		for _, c := range l.items {
			keep[c.key()] = true
		}
	}
	for key := range pictureFiles() {
		if !keep[key] {
			for _, what := range []string{"-s.png", "-l.png", mapInfoEnd, readmeEnd, noPicture} {
				os.Remove(picturePath(key, what))
			}
		}
	}
}

// planned starts a run by the plan, or one that a restart of the service interrupted.
func (p *pictures) planned(now time.Time) {
	r := p.progress()
	if r.active() {
		return
	}
	var on struct {
		Limit    int
		What     []string
		Auto, On bool
	}
	if p.srv.db.jsonOption(picturesResume, &on); on.On {
		if len(on.What) == 0 { // from a version without maps
			on.What = []string{"newgrf"}
		}
		p.start(pictureOptions{Limit: on.Limit, What: on.What}, on.Auto)
		return
	}
	var last *found
	if r != nil {
		last = &found{Time: r.Start, Error: r.Error}
	}
	if p.srv.db.plan("pictures").due(now, last) {
		o := p.srv.db.pictureOptions()
		p.start(pictureOptions{Limit: o.Limit, What: o.What}, true)
	}
}
