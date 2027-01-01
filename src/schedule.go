package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"regexp"
	"slices"
	"time"
)

// Regular checks for updates. They only look for new versions and never install anything.

// checkPlan says when to look: every day or on one day of the week, in the time zone of the server.
type checkPlan struct {
	Every string    `json:"every"` // off, day or week
	Day   int       `json:"day"`   // 0 is Sunday
	Time  string    `json:"time"`  // HH:MM
	Since time.Time `json:"since"` // when the plan was made, so that it does not start with a missed check
}

// found is the result of the last check.
type found struct {
	Time     time.Time     `json:"time"`
	Error    string        `json:"error,omitempty"`
	Detail   string        `json:"detail,omitempty"`
	Releases []Release     `json:"releases,omitempty"`
	Games    []GameRelease `json:"games,omitempty"`
	Mods     []modUpdate   `json:"mods,omitempty"`
	Addons   []modUpdate   `json:"addons,omitempty"`
	Unfit    []string      `json:"unfit,omitempty"`
	For      string        `json:"for,omitempty"` // version of the game that mods were checked for
	Auto     bool          `json:"auto"`
}

var clockForm = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

func (p *checkPlan) valid() bool {
	return (p.Every == "off" || p.Every == "day" || p.Every == "week") && p.Day >= 0 && p.Day <= 6 && clockForm.MatchString(p.Time)
}

// last returns the latest planned moment that is not after now.
func (p *checkPlan) last(now time.Time) time.Time {
	c, err := time.Parse("15:04", p.Time)
	if err != nil || p.Every != "day" && p.Every != "week" {
		return time.Time{}
	}
	for back := 0; ; back++ {
		t := time.Date(now.Year(), now.Month(), now.Day()-back, c.Hour(), c.Minute(), 0, 0, now.Location())
		if !t.After(now) && (p.Every == "day" || int(t.Weekday()) == p.Day) {
			return t
		}
	}
}

// due reports whether a check is needed. A failed one is repeated after an hour.
func (p *checkPlan) due(now time.Time, f *found) bool {
	t := p.last(now)
	if t.IsZero() || !t.After(p.Since) {
		return false
	}
	return f == nil || f.Time.Before(t) || f.Error != "" && now.Sub(f.Time) > time.Hour
}

func (s *store) jsonOption(name string, v any) {
	if t, err := s.option(name); err != nil {
		log.Printf("option %s: %v", name, err)
	} else if t != "" {
		json.Unmarshal([]byte(t), v)
	}
}

func (s *store) setJSONOption(name string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.setOption(name, string(b))
}

func (s *store) plan(kind string) *checkPlan {
	p := &checkPlan{Every: "off", Day: 1, Time: "04:30"}
	s.jsonOption("check_plan_"+kind, p)
	return p
}

// lastCheck returns the result of the last check without versions that are installed by now.
func (s *server) lastCheck(ctx context.Context, kind string) *found {
	f := &found{}
	s.db.jsonOption("check_found_"+kind, f)
	if f.Time.IsZero() {
		return nil
	}
	f.Releases = newerReleases(f.Releases)
	if len(f.Mods) > 0 {
		s.mods.mu.Lock()
		files := s.mods.files
		s.mods.mu.Unlock()
		f.Mods = slices.DeleteFunc(f.Mods, func(u modUpdate) bool {
			return slices.ContainsFunc(files, func(x *modFile) bool { return x.ID == u.ID && x.MD5 == u.MD5 }) ||
				files != nil && !slices.ContainsFunc(files, func(x *modFile) bool { return x.ID == u.ID })
		})
	}
	if len(f.Addons) > 0 {
		files := s.addons.records()
		f.Addons = slices.DeleteFunc(f.Addons, func(u modUpdate) bool {
			ours := func(x *addonFile) bool { return x.Type == u.Type && x.ID == u.ID }
			return !slices.ContainsFunc(files, ours) || slices.ContainsFunc(files, func(x *addonFile) bool { return ours(x) && x.MD5 == u.MD5 })
		})
	}
	if len(f.Games) > 0 {
		have, list := s.installed.get(ctx, s.cfg), f.Games
		f.Games = nil
		for _, g := range list {
			if newerGame(g.Version, have) {
				f.Games = append(f.Games, g)
			}
		}
	}
	return f
}

func (f *found) versions() (out []string) {
	if f != nil {
		for _, r := range f.Releases {
			out = append(out, r.Version)
		}
		for _, g := range f.Games {
			out = append(out, g.Version)
		}
		for _, m := range append(slices.Clone(f.Mods), f.Addons...) {
			out = append(out, m.Name+" "+m.Version)
		}
	}
	return out
}

// check looks for new versions and stores the result. kind is app, game or mods.
func (s *server) check(ctx context.Context, kind string, auto bool) (*found, error) {
	f := &found{Time: time.Now().UTC(), Auto: auto}
	var err error
	if kind == "mods" {
		if f.Mods, f.Unfit, f.For, err = s.mods.checkMods(ctx); err == nil {
			f.Addons, err = s.addons.updates(ctx)
		}
		if err != nil {
			var d detailError
			if errors.As(err, &d) {
				err = &updateError{d.code, d.detail}
			}
		}
	} else if kind == "game" {
		var g *GameRelease
		if g, err = latestGame(ctx); err == nil {
			f.Games = []GameRelease{*g}
		}
	} else {
		var base string
		if base, err = s.db.updateURL(); err == nil {
			f.Releases, err = fetchReleases(ctx, base)
			f.Releases = newerReleases(f.Releases)
		}
	}
	if err != nil {
		var u *updateError
		if !errors.As(err, &u) {
			return nil, err
		}
		if ctx.Err() != nil {
			return nil, err
		}
		if old := s.lastCheck(ctx, kind); old != nil { // keep what is already known
			f.Releases, f.Games, f.Mods, f.Addons, f.Unfit = old.Releases, old.Games, old.Mods, old.Addons, old.Unfit
		}
		f.Error, f.Detail = u.code, u.detail
	}
	if e := s.db.setJSONOption("check_found_"+kind, f); e != nil {
		return nil, e
	}
	s.hub.broadcast("updates", nil)
	if kind == "mods" {
		s.hub.broadcast("mods", nil)
	}
	return s.lastCheck(ctx, kind), err
}

func (s *server) watchUpdates(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		s.pictures.planned(time.Now())
		s.autoClient(ctx)
		s.planGeo(ctx, time.Now())
		for _, kind := range []string{"app", "game", "mods"} {
			before := s.lastCheck(ctx, kind)
			// Another version of the game may need other versions of mods.
			moved := kind == "mods" && before != nil && before.For != "" && s.game.snapshot().Game.Connected && before.For != s.mods.gameVersion() && time.Since(before.Time) > time.Hour
			if !moved && !s.db.plan(kind).due(time.Now(), before) {
				continue
			}
			known := map[string]bool{}
			for _, v := range before.versions() {
				known[v] = true
			}
			f, err := s.check(ctx, kind, true)
			if err != nil {
				log.Printf("planned check for updates (%s): %v", kind, err)
			}
			for _, v := range f.versions() {
				if !known[v] {
					log.Printf("planned check for updates (%s): %s is available", kind, v)
				}
			}
		}
	}
}
