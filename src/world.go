package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"unicode/utf8"
)

// Changes of towns, industries, stations, signs and land, carried out by the game script.

type worldChange struct {
	Op           string
	Item         int
	Company      int
	Value        json.RawMessage
	Size         int
	City         bool
	X, Y, X2, Y2 int
}

func (s *server) getWorld(w http.ResponseWriter, r *http.Request, _ *Admin) {
	list := r.URL.Query().Get("list")
	switch list {
	case "towns", "industries", "stations", "signs", "industry_types":
	default:
		fail(w, http.StatusBadRequest, "bad_request")
		return
	}
	rows, err := s.script(r.Context(), 0, "world_"+list, nil)
	if err != nil {
		scriptFail(w, err)
		return
	}
	if rows == nil {
		rows = []json.RawMessage{}
	}
	reply(w, rows)
}

// maxArea limits changes of land, a single request must not keep the script busy for long.
const maxArea = 64

func (c *worldChange) check(mapX, mapY int) (map[string]any, bool) {
	req := map[string]any{"item": c.Item}
	number := func(lo, hi int) bool {
		var n int
		if json.Unmarshal(c.Value, &n) != nil || n < lo || n > hi {
			return false
		}
		req["value"] = n
		return true
	}
	text := func(lo, hi int) bool {
		var t string
		if json.Unmarshal(c.Value, &t) != nil {
			return false
		}
		t = cleanText(t)
		req["value"] = t
		n := utf8.RuneCountInString(t)
		return n >= lo && n <= hi
	}
	inMap := func(x, y int) bool { return x > 0 && y > 0 && x < mapX-1 && y < mapY-1 }
	place := func() bool { req["x"], req["y"] = c.X, c.Y; return inMap(c.X, c.Y) }
	area := func() bool {
		x1, x2, y1, y2 := min(c.X, c.X2), max(c.X, c.X2), min(c.Y, c.Y2), max(c.Y, c.Y2)
		req["x"], req["y"], req["x2"], req["y2"] = x1, y1, x2, y2
		return inMap(x1, y1) && inMap(x2, y2) && x2-x1 < maxArea && y2-y1 < maxArea
	}
	company := func(optional bool) bool {
		req["company"] = c.Company
		return c.Company >= 1 && c.Company <= 15 || optional && c.Company == 0
	}
	switch c.Op {
	case "town_name", "station_name", "sign_name":
		return req, text(1, 30)
	case "town_expand":
		return req, number(1, 500)
	case "town_growth":
		return req, number(-1, 880)
	case "town_rating":
		return req, number(-2000, 2000) && company(false)
	case "town_action":
		return req, number(0, 7) && company(false)
	case "town_found":
		req["size"], req["city"] = c.Size, c.City
		return req, text(0, 30) && place() && c.Size >= 0 && c.Size <= 2
	case "industry_level":
		return req, number(4, 128)
	case "industry_flags":
		return req, number(0, 15)
	case "industry_build", "raise", "lower":
		return req, place()
	case "sign_add":
		return req, text(1, 30) && place()
	case "sign_remove":
		return req, true
	case "news":
		return req, text(1, 200)
	case "level", "trees", "clear":
		return req, area()
	}
	return nil, false
}

func (s *server) postWorld(w http.ResponseWriter, r *http.Request, a *Admin) {
	var in worldChange
	if !readJSON(w, r, &in) {
		return
	}
	g := s.game.snapshot().Game
	req, ok := in.check(g.MapX, g.MapY)
	if !ok {
		fail(w, http.StatusBadRequest, "bad_value")
		return
	}
	if _, err := s.script(r.Context(), in.Company, "world_"+in.Op, req); err != nil {
		scriptFail(w, err)
		return
	}
	detail, _ := json.Marshal(req)
	s.log(a, "world", "%s", fmt.Sprintf("%s %s", in.Op, detail))
	reply(w, map[string]bool{"ok": true})
}
