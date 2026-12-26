package main

import (
	"fmt"
	"math"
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
	b := pcFonts.brokenText([]styledRow{{cells: styledRows([][]msgPiece{{{Text: "1. " + strings.Repeat("abc ", 60)}}}, nil)[0].cells, text: true}}, windowWidth, "left")
	if len(b) < 2 || b[1].cells[0].r != nbsp || !b[1].next {
		t.Error("no indent")
	}
}

// Lines have to begin at the same place whatever scale of the interface a player has.
func TestLayoutAtScales(t *testing.T) {
	text := "Welcome to [CZ] OpenTTD - Europe (no map restart), Falco!\n\n1. Be polite and play fair.\n2. Do not block tracks, roads or stations of others.\n" +
		"3. Do not cause crashes and do not flood the land of others.\n4. Do not buy land or build tracks only to be in the way.\n" +
		"7. If the owner of a company does not play for 30 days, the company is deleted.\n8. A company without vehicles is deleted when nobody plays it for 24 hours.\n" +
		"9. Companies per player: 1 at most.\n10. Choose a name of your own. Who is called just Player is disconnected after 5 minutes.\n" +
		"12. Do not change your name all the time. More than 3× in 1 hour brings a warning and then a disconnection.\n13. Nestav koleje jen proto, aby překážely ostatním hráčům."
	for f, font := range []string{"n", "b", "m", "t"} {
		for _, align := range []string{"left", "right"} {
			rows := pcFonts.brokenText(styledRows([][]msgPiece{{{Text: "{text}", Font: font}}}, map[string]string{"text": text}), windowWidth, align)
			worst, at := 0.0, 0
			for i, s := range pcFonts.scales {
				if s%25 != 0 {
					continue // the slider of the game stops at these
				}
				lo, hi := math.Inf(1), 0.0
				for _, r := range rows {
					if len(r.cells) > 0 {
						w := pcFonts.widths(r.cells)[i] / 2 * 100 / float64(s)
						lo, hi = min(lo, w), max(hi, w)
					}
				}
				if hi-lo > worst {
					worst, at = hi-lo, s
				}
			}
			if worst > []float64{7, 8.5, 0.1, 23}[f] { // tiny letters are only a few pixels wide
				t.Errorf("font %d %s: lines differ by %.1f at %d %%", f, align, worst, at)
			}
		}
	}
}

// Texts of a list start below each other, whatever the number of digits is.
func TestListColumn(t *testing.T) {
	text := "Rules:\n9. Words of a rule that needs more than one line, because it is long.\n10. Words\n111. Words of a rule that needs more than one line, too, because it is long.\n2026. A year is no number of a list."
	for f, font := range []string{"n", "b", "m"} {
		for name, m := range map[string]*measure{"pc": pcFonts, "web": webFonts} {
			rows := m.brokenText(styledRows([][]msgPiece{{{Text: "{text}", Font: font}}}, map[string]string{"text": text}), windowWidth, "left")
			for i, s := range m.scales {
				if s%25 != 0 {
					continue
				}
				lo, hi, seen := math.Inf(1), 0.0, 0
				for _, r := range rows[1 : len(rows)-1] {
					at := 0
					for at < len(r.cells) && strings.ContainsRune("0123456789. \u00a0", r.cells[at].r) {
						at++
					}
					if at == len(r.cells) || r.cells[0].r == '2' || string(r.cells[at].r) == "A" {
						continue
					}
					w := m.widths(r.cells[:at])[i] * 100 / float64(s)
					lo, hi, seen = min(lo, w), max(hi, w), seen+1
				}
				if seen < 5 || hi-lo > 5 { // the live game has wide spaces in large letters
					t.Errorf("%s font %d at %d %%: texts of %d lines start %.1f apart", name, f, s, seen, hi-lo)
				}
			}
		}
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
	add := func(id int, ip string) {
		s.Clients = append(s.Clients, Client{ID: uint32(id), Key: fmt.Sprint("k", id), IP: ip, joined: true})
	}
	for i := 1; i <= 5; i++ {
		add(i, fmt.Sprint("192.0.2.", i))
	}
	add(6, "192.0.2.1") // a second game of the first player
	add(7, "192.0.2.5") // and of the one it is about
	add(8, "192.0.2.8") // has just come
	s.Clients = append(s.Clients, Client{ID: 9, Key: "w", Web: true, joined: true})
	here := func(c Client) time.Duration {
		if c.ID == 8 {
			return time.Minute
		}
		return time.Hour
	}
	b := &ballot{rule: "vote_kick", target: s.Clients[4], voices: map[string]bool{"192.0.2.1": true, "192.0.2.5": true, "192.0.2.8": true}}
	b.who = voters(s, b, here, 10*time.Minute)
	b.need = needed(b.rule, len(b.who), 60)
	if yes, passed, failed := b.count(s); len(b.who) != 4 || b.need != 3 || yes != 1 || passed || failed {
		t.Error(b.who, b.need, yes, passed, failed)
	}
	b.voices["192.0.2.2"], b.voices["192.0.2.3"] = false, false
	if _, _, failed := b.count(s); !failed {
		t.Error("cannot pass any more")
	}
	b.voices["192.0.2.2"], b.voices["192.0.2.3"] = true, true
	if _, passed, _ := b.count(s); !passed {
		t.Error("did not pass")
	}
	s.Clients = s.Clients[1:3] // the others leave, that must not make it easier
	if _, passed, failed := b.count(s); passed || !failed {
		t.Error("two players decided")
	}
	for all, want := range map[int]int{1: 3, 2: 3, 4: 3, 5: 3, 8: 5, 10: 6} {
		if n := needed("vote_kick", all, 51); n != want {
			t.Error(all, n)
		}
	}
	if voiceOf(Client{IP: "2001:db8::1"}) != voiceOf(Client{IP: "2001:db8::2"}) || voiceOf(Client{Key: "a"}) != "a" {
		t.Error("addresses")
	}
	g, err := parseRules(`{"rules":{"vote_kick":{"on":true,"number":50,"options":{"voters":2,"wait":5}}}}`)
	if err != nil || g.num("vote_kick") != 51 || g.opt("vote_kick", "voters") != 3 || g.opt("vote_kick", "stay") != 10 || g.check() != nil {
		t.Error(err, g.Rules["vote_kick"])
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
	now, y1950, y2050 := time.Now(), func() int64 { return 1950 }, func() int64 { return 2050 }
	old := mapLife{Date: "1950-01-01", Began: now}
	if !g.mapIsOver(s, old, y1950, now) || g.mapIsOver(s, old, y2050, now) || g.mapIsOver(s, mapLife{Date: "2050-01-01", Began: now}, y1950, now) {
		t.Error("new map")
	}
	only := func(from string, o map[string]int64) {
		o["notice"] = 1
		if _, ok := o["year"]; !ok {
			o["year"] = 0
		}
		on(mapRule, func(r *ruleState) { r.Options, r.From = o, from })
		if err := g.check(); err != nil {
			t.Error(o, err)
		}
	}
	only("", map[string]int64{"years": 10})
	for date, over := range map[string]bool{"1959-12-31": false, "1960-01-01": true} {
		if g.mapIsOver(Snapshot{Game: GameInfo{Date: date}}, old, y1950, now) != over {
			t.Error(date)
		}
	}
	if cs := mapSentence(g.Rules[mapRule], "cs"); cs != "Nová mapa začne po 10 herních letech." {
		t.Error(cs)
	}
	only("start.sav", map[string]int64{"days": 7})
	if en := mapSentence(g.Rules[mapRule], "en"); g.mapIsOver(s, old, y1950, now.Add(7*24*time.Hour-time.Minute)) || !g.mapIsOver(s, old, y1950, now.Add(7*24*time.Hour)) || en != "The map starts over after 7 days." {
		t.Error("days", en)
	}
	// A saved game with a rich company must not end the map at once.
	only("start.sav", map[string]int64{"value": 1000})
	rich := Snapshot{Game: GameInfo{Date: "1980-05-01"}, Companies: []Company{{ID: 1, Value: 2000}}}
	if !g.mapIsOver(rich, old, y1950, now) || g.mapIsOver(rich, mapLife{Date: "1980-05-01", Began: now.Add(-time.Hour), Fresh: true, Rich: 1500}, y1950, now) {
		t.Error("value")
	}
	born := func() string { return "1950-01-01" }
	l := mapLife{Date: "1950-01-01", Began: now.Add(-time.Hour), Pending: true}
	if l.next(rich, false, born, now) != l {
		t.Error("the map has not changed yet")
	}
	l = l.next(Snapshot{Game: s.Game, Companies: rich.Companies}, true, born, now) // the date of the old map
	if l = l.next(rich, false, born, now.Add(time.Second)); l.Date != "1980-05-01" || !l.Fresh || l.Pending || l.Rich != 2000 {
		t.Errorf("%+v", l)
	}
	if l = l.next(Snapshot{Game: GameInfo{Seed: 5, Date: "1960-01-01"}}, true, born, now.Add(time.Hour)); l.Date != "1950-01-01" || l.Fresh {
		t.Errorf("%+v", l)
	}
	g.Lang = "en"
	on(mapRule, func(r *ruleState) {
		r.Server, r.Options = "Europe ({restart})", map[string]int64{"year": 2050, "years": 0, "days": 7, "value": 0, "notice": 1}
	})
	if n := g.serverName(); n != "Europe (map restart in 2050 or every 7 days)" || g.check() != nil {
		t.Error(n)
	}
	on(mapRule, func(r *ruleState) { r.On = false })
	if n := g.serverName(); n != "Europe (no map restart)" {
		t.Error(n)
	}
	on(mapRule, func(r *ruleState) { r.Server = strings.Repeat("x", 80) })
	if g.check() == nil {
		t.Error("the name is too long for the game")
	}
	for name, ok := range map[string]bool{"": true, "season {year}": true, "../x": false, "a..b": false, "{x}": false} {
		if validMapSave(name) != ok {
			t.Error(name)
		}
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
