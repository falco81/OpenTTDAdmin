package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestLayout(t *testing.T) {
	long := []string{}
	for i := 1; i <= 15; i++ {
		long = append(long, fmt.Sprintf("%d. This is a rule of the server with enough words to need more than one line in a window, and even some more of them.", i))
	}
	train := [][]msgPiece{{{Text: "  o  o  ", Font: "m"}}, {}, {{Text: "{text}", Font: "b"}}}
	for _, align := range msgAligns {
		got, err := pcFonts.layout(train, map[string]string{"text": strings.Join(long, "\n")}, "window", align)
		if err != nil || len(got) != 2 && len(got) != 3 {
			t.Fatal(align, len(got), err)
		}
		all := ""
		for n, p := range got {
			if rowsHeight(p) > pageHeight {
				t.Error("too tall", n)
			}
			for _, r := range p {
				if w := pcFonts.widthOf(r.cells); r.text && align != "" && len(r.cells) > 0 && (w < windowWidth-2 || w > windowWidth+2) {
					t.Errorf("%s: width %d", align, w)
				}
				for _, c := range r.cells {
					all += string(c.r)
				}
				all += "\n"
			}
			if !strings.Contains(all, fmt.Sprintf("%d / %d", n+1, len(got))) {
				t.Error("no number of the page")
			}
		}
		for i := 1; i <= 15; i++ {
			if !strings.Contains(all, fmt.Sprintf("%d. This", i)) {
				t.Error(align, "lost rule", i)
			}
		}
		if !strings.Contains(all, "o") {
			t.Error("the look is lost")
		}
	}
	short, err := pcFonts.layout(train, map[string]string{"text": "Hello"}, "window", "")
	if err != nil || len(short) != 1 || len(short[0]) != 3 || len(short[0][2].cells) != 5 {
		t.Error(short, err)
	}
	if _, err := pcFonts.layout(train, map[string]string{"text": strings.Repeat("W", 600)}, "news", "left"); err != nil && err != codeError("msg_long") {
		t.Error(err)
	}
	b := pcFonts.broken(styledRow{cells: styledRows([][]msgPiece{{{Text: "1. " + strings.Repeat("abc ", 60)}}}, nil)[0].cells}, windowWidth, "left")
	if len(b) < 2 || b[1].cells[0].r != nbsp || !b[1].next {
		t.Error("no indent")
	}
}

func TestContest(t *testing.T) {
	now := time.Date(2026, 12, 26, 19, 0, 0, 0, time.Local) // Saturday
	for _, c := range []struct {
		every, day, clock int64
		want              string
	}{{0, 0, 1200, "2026-12-27 20:00"}, {0, 6, 1200, "2026-12-26 20:00"}, {0, 6, 1080, "2027-01-02 18:00"}, {1, 0, 1080, "2026-12-27 18:00"}, {2, 0, 0, "2027-01-01 00:00"}} {
		if got := contestEnd(map[string]int64{"every": c.every, "day": c.day, "clock": c.clock}, now).Format("2006-01-02 15:04"); got != c.want {
			t.Error(c, got)
		}
	}
	n := &contestRun{What: 1, Firms: map[string]*contestFirm{}}
	s := func(a, b int) Snapshot {
		return Snapshot{Companies: []Company{{ID: 1, Name: "A", Founded: 1950, Delivered: a}, {ID: 2, Name: "B", Founded: 1950, Delivered: b}}}
	}
	for _, x := range [][2]int{{100, 0}, {150, 10}, {20, 300}} {
		n.update(s(x[0], x[1]))
	}
	if l := n.ranking(); l[0].Name != "B" || l[0].Points != 300 || l[1].Points != 70 {
		t.Error(l)
	}
	n.update(Snapshot{})
	if len(n.Firms) != 0 {
		t.Error("a company that is gone stays")
	}
}

func TestVoteCount(t *testing.T) {
	s := Snapshot{}
	for i := 1; i <= 5; i++ {
		s.Clients = append(s.Clients, Client{ID: uint32(i), Key: fmt.Sprint("k", i), joined: true})
	}
	s.Clients = append(s.Clients, Client{ID: 6, Key: "k1", joined: true}, Client{ID: 7, Key: "w", Web: true, joined: true})
	b := &ballot{rule: "vote_kick", target: s.Clients[4], voices: map[string]bool{"k1": true, "k5": false, "gone": true}}
	yes, need, passed, failed := b.count(s, 60)
	if yes != 1 || need != 3 || passed || failed {
		t.Error(yes, need, passed, failed)
	}
	b.voices["k2"], b.voices["k3"] = false, false
	if _, _, _, failed = b.count(s, 60); !failed {
		t.Error("cannot pass any more")
	}
	b.voices["k2"], b.voices["k3"] = true, true
	if _, _, passed, _ = b.count(s, 60); !passed {
		t.Error("did not pass")
	}
}

func TestNewRules(t *testing.T) {
	g, err := parseRules("")
	if err != nil || g.check() != nil {
		t.Fatal(err, g.check())
	}
	for i := range ruleDefs {
		d := &ruleDefs[i]
		for _, l := range []string{"en", "cs"} {
			if s := d.sentence(g.Rules[d.Key], l); s == "" || strings.Contains(s, "{") {
				t.Errorf("%s: %q", d.Key, s)
			}
		}
	}
	on := func(key string, f func(*ruleState)) {
		r := g.Rules[key]
		r.On = true
		if f != nil {
			f(&r)
		}
		g.Rules[key] = r
	}
	on("admin_preview", nil)
	if g.text() != "" {
		t.Error("players need not know", g.text())
	}
	on("away_delete", nil)
	on("owner_notice", nil)
	if en, cs := g.noticeFor("X", awayCompany{idle: 28 * secondsInDay, vehicles: 1}); !strings.Contains(en, "deleted in 2 days") || !strings.Contains(cs, "za 2 dny") {
		t.Error(en, cs)
	}
	if en, _ := g.noticeFor("X", awayCompany{idle: 5 * secondsInDay, vehicles: 1}); en != "" {
		t.Error(en)
	}
	on(mapRule, nil)
	s := Snapshot{Game: GameInfo{Date: "2050-01-01"}}
	if !g.mapIsOver(s, func() int64 { return 1950 }) || g.mapIsOver(s, func() int64 { return 2050 }) {
		t.Error("new map")
	}
	on(mapRule, func(r *ruleState) { r.Options = map[string]int64{"notice": 0} })
	if g.check() == nil {
		t.Error("a wrong number was accepted")
	}
}

func TestNarrow(t *testing.T) {
	for _, x := range builtinTemplates() {
		rows := narrow(styledRows(x.Lines, map[string]string{"server": "S", "text": "T"}))
		for _, r := range rows {
			s := ""
			for _, c := range r.cells {
				s += string(c.r)
			}
			t.Log(s + "|")
			if len(r.cells) > 0 && r.cells[0].f == 2 && len(r.cells) > windowColumns {
				t.Errorf("%s: %d letters", x.Builtin, len(r.cells))
			}
		}
	}
}
