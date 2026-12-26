package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestMessagePiecesFitTheGameScript(t *testing.T) {
	b, err := os.ReadFile("../gamescript/lang/english.txt")
	if err != nil {
		t.Fatal(err)
	}
	texts := map[string]string{}
	for _, l := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(l, ":"); ok {
			texts[k] = v
		}
	}
	lines := [][]msgPiece{{{"a ", "", ""}, {"  b", "red", "m"}, {" ", "blue", "m"}, {"c", "red", "m"}}, {}, {{string(rune(0xE2B4)) + " x {text}", "cream", "b"}}}
	got, err := messagePieces(lines, map[string]string{"text": "1\n{text}"})
	if err != nil {
		t.Fatal(err)
	}
	want := [][2]string{
		{"{NORMAL_FONT}{BLACK}{RAW_STRING}", "a\u00a0"},
		{"{MONO_FONT}{RED}{RAW_STRING}{}", "\u00a0\u00a0b c"},
		{"{NORMAL_FONT}{BLACK}{RAW_STRING}{}", ""},
		{"{NORMAL_FONT}{CREAM}{TRAIN}{BIG_FONT}{RAW_STRING}{}", " x 1"},
		{"{BIG_FONT}{CREAM}{RAW_STRING}", "{text}"},
	}
	if len(got) != len(want) {
		t.Fatalf("%q", got)
	}
	for i, w := range want {
		if s := texts[fmt.Sprintf("STR_T%d", got[i][0])]; s != w[0] || got[i][1] != w[1] {
			t.Errorf("%d: %q %q, want %q", i, s, got[i][1], w)
		}
	}
	if texts[fmt.Sprintf("STR_M%d", maxPieces/3)] == "" || texts[fmt.Sprintf("STR_M%d", maxPieces/3+1)] != "" {
		t.Error("maxPieces differs from the language file")
	}
	for _, c := range []struct {
		l    [][]msgPiece
		code string
	}{{[][]msgPiece{{}}, "msg_empty"}, {[][]msgPiece{{{strings.Repeat("x", 9000), "", ""}}}, "msg_long"}, {func() (l [][]msgPiece) {
		for range maxPieces + 1 {
			l = append(l, single("x", "", ""))
		}
		return
	}(), "msg_pieces"}} {
		if _, err := messagePieces(c.l, nil); err == nil || err.Error() != c.code {
			t.Errorf("%v, want %s", err, c.code)
		}
	}
}

func TestOriginalMessages(t *testing.T) {
	ids := map[string]string{}
	for _, x := range builtinTemplates() {
		ids[x.Builtin] = x.Builtin
		if err := x.check(); err != nil {
			t.Errorf("%s: %v", x.Builtin, err)
		}
		// A picture keeps its shape only when all of its lines are equally long.
		n := 0
		for _, l := range x.Lines {
			w := 0
			for _, p := range l {
				if p.Font == "m" {
					w += len(p.Text)
				}
			}
			if x.Builtin == "warning" || w == 0 || strings.HasPrefix(l[0].Text, "===") {
				continue
			}
			if n == 0 {
				n = w
			}
			if n != w {
				t.Errorf("%s: lines of %d and %d", x.Builtin, n, w)
			}
		}
	}
	for _, r := range builtinRules(ids, "en") {
		if r.Template == "" {
			t.Errorf("%s has no template", r.Event)
		}
		if err := r.check(); err != nil {
			t.Errorf("%s: %v", r.Event, err)
		}
		if r.Enabled, r.Texts = true, nil; r.check() == nil {
			t.Errorf("%s can be on without a text", r.Event)
		}
	}
	bad := &msgTemplate{Name: "x", Lines: [][]msgPiece{single("no place", "", "")}}
	if err := bad.check(); err == nil || err.Error() != "msg_no_text" {
		t.Error(err)
	}
}

func TestHasWord(t *testing.T) {
	for _, c := range []struct {
		text string
		want bool
	}{{"!rules", true}, {"please !rules!", false}, {"help me", true}, {"helper", false}, {"how do i play", true}, {"what?", false}} {
		if hasWord(c.text, "!Rules, help,do I play,") != c.want {
			t.Errorf("%q", c.text)
		}
	}
}

func TestWatcher(t *testing.T) {
	m := &messages{turn: map[string]int{}, sent: map[string]time.Time{}, firsts: map[uint32]bool{7: true}}
	m.srv = &server{game: newGame("", nil, newHub())}
	w := &watcher{m: m, start: map[string]time.Time{}, once: map[string]bool{}, slowSaid: map[string]bool{}}
	var got []string
	rule := &msgRule{ID: "r", Number: 1000}
	fire := func(h happened) {
		if h.match == nil || h.match(rule) {
			v, _ := json.Marshal(h.vars)
			got = append(got, h.event+string(v))
		}
	}
	now := time.Now()
	s := Snapshot{Clients: []Client{{ID: 2, Name: "Old"}}, Companies: []Company{{ID: 1, Name: "A", Value: 500, Founded: 1}}}
	w.baseline(Snapshot{}, now)
	step := func(want ...string) {
		t.Helper()
		got = nil
		now = now.Add(5 * time.Second)
		fresh := now.Sub(w.since) < 10*time.Second
		w.players(s, fresh, fire)
		w.companies(s, now, fresh, fire)
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	step() // what is there right after a connection is not news
	step()
	s.Clients = append(s.Clients, Client{ID: 7, Name: "New"}, Client{ID: 8, Name: "Web", Web: true, joined: true})
	step() // still loads the map
	s.Clients[1].joined = true
	step(`player_first{"player":"New"}`, `player_joined{"player":"New"}`)
	s.Clients = s.Clients[1:]
	step(`player_left{"player":"Old"}`)
	s.Clients = append(s.Clients, Client{ID: 9, Name: "Slow", joined: true})
	step() // the server does not know yet who it is
	m.firsts[9] = true
	step(`player_first{"player":"Slow"}`, `player_joined{"player":"Slow"}`)
	s.Clients = s.Clients[:len(s.Clients)-1]
	step(`player_left{"player":"Slow"}`)
	s.Companies = append(s.Companies, Company{ID: 2, Name: "B", Founded: 9, Value: 1})
	step()
	step(`company_new{"company":"B","player":""}`)
	s.Companies[1].Value = 2000
	step(`company_value{"company":"B","value":"£2,000"}`, `company_leader{"company":"B","previous":"A","value":"£2,000"}`)
	s.Companies[1].Value = 900
	step()
	s.Companies[1].Value = 1500
	step() // said once
	w.m.srv.game.closed = map[int]int{2: 2}
	s.Companies = s.Companies[:1]
	step(`company_bankrupt{"company":"B"}`)
	if r := w.ranking(); r["first"] != "A (£500)" || r["second"] != "–" {
		t.Error(r)
	}
}

func TestTimes(t *testing.T) {
	r := []*msgRule{{ID: "d", Event: "daily", Enabled: true, Time: "20:00", Days: []int{5}}, {ID: "c", Event: "calendar", Enabled: true, Time: "20:00", Date: "12-25"}, {ID: "i", Event: "interval", Enabled: true, Minutes: 2}}
	w := &watcher{m: &messages{rules: r}, start: map[string]time.Time{}}
	n := map[string]int{}
	at := time.Date(2026, 12, 25, 19, 58, 0, 0, time.Local) // a Friday
	for range 24 * 3600 {
		at = at.Add(time.Second)
		w.times(at, func(h happened) { n[h.event]++ })
	}
	if n["daily"] != 1 || n["calendar"] != 1 || n["interval"] != 719 {
		t.Error(n)
	}
}

func TestYearsAndSpeed(t *testing.T) {
	w := &watcher{start: map[string]time.Time{}, slowSaid: map[string]bool{}, firms: map[int]*seenCompany{1: {Company: Company{Name: "A", Value: 5}}}}
	r := &msgRule{ID: "r", Number: 10}
	var got []string
	fire := func(h happened) {
		if h.match(r) {
			got = append(got, h.event+h.vars["first"]+h.vars["value"])
		}
	}
	for _, y := range []int{1958, 1959, 1960, 1960, 1961, 1970} {
		w.years(y, fire)
	}
	if s := strings.Join(got, "|"); s != "new_yearA (£5)|new_yearA (£5)" {
		t.Error(s)
	}
	got, r.Number = nil, 1960
	w.year = 1959
	w.years(1960, fire)
	w.years(1961, fire)
	if s := strings.Join(got, "|"); s != "new_yearA (£5)|year_reached" {
		t.Error(s)
	}
	got, r.Number = nil, 70
	at := time.Now()
	run := func(v float64, minutes int) {
		for range minutes * 60 {
			at = at.Add(time.Second)
			w.speed(at, v, fire)
		}
	}
	run(50, 2)
	run(100, 1) // a short hiccup
	run(50, 10)
	run(72, 1) // not quite well yet
	run(50, 10)
	run(100, 1)
	run(40, 4)
	if s := strings.Join(got, "|"); s != "server_slow50 %|server_slow40 %" {
		t.Error(s)
	}
}
