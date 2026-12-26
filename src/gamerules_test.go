package main

import (
	"strings"
	"testing"
	"time"
)

func TestRulesText(t *testing.T) {
	g, err := parseRules("")
	if err != nil || g.text() != "" {
		t.Fatalf("nothing is on: %q %v", g.text(), err)
	}
	set := func(key string, n int64) { g.Rules[key] = ruleState{On: true, Number: n} }
	set("fair", 0)
	set("away_open", 7)
	set("away_delete", 1)
	set("spectators", 60)
	set("protect_rich", 10000000)
	g.Own = []ownRule{{On: true, Text: "Own rule."}, {On: false, Text: "Hidden."}}
	if err := g.check(); codeOf2(err) != "rules_order" {
		t.Errorf("order: %v", err)
	}
	set("away_delete", 30)
	if err := g.check(); err != nil {
		t.Fatal(err)
	}
	g.Lang = "cs"
	want := []string{"1. Chovej se slušně", "2. Own rule.", "3. Když majitel firmy nehraje 7 dní", "4. Když majitel firmy nehraje 30 dní", "5. Firmy s hodnotou od £10,000,000", "6. Kdo jen přihlíží, toho server po 60 minutách"}
	lines := strings.Split(g.text(), "\n")
	if len(lines) != len(want) {
		t.Fatalf("lines: %q", lines)
	}
	for i, w := range want {
		if !strings.HasPrefix(lines[i], w) {
			t.Errorf("%q does not start with %q", lines[i], w)
		}
	}
	g.Rules["away_delete"] = ruleState{Number: 30}
	if strings.Contains(g.text(), "£10") {
		t.Error("protection is told although nothing is deleted")
	}
	g.Rules["fair"] = ruleState{On: true, Text: "Be nice."}
	if g.Lang = "both"; strings.Count(g.text(), "Be nice.") != 2 || !strings.Contains(g.text(), "after 60 minutes") {
		t.Errorf("both: %q", g.text())
	}
	for n, w := range map[int64]string{1: "1 den", 3: "3 dny", 7: "7 dní"} {
		if got := amount(n, "days", "cs", false); got != w {
			t.Errorf("%d: %q", n, got)
		}
	}
	if got := amount(1, "hours", "en", false); got != "1 hour" {
		t.Error(got)
	}
	g.Rules["bad_words"] = ruleState{On: true, Number: 1, Words: " , "}
	if err := g.check(); err != nil || g.Rules["bad_words"].Words != commonRudeWords {
		t.Errorf("no words: %v", err)
	}
}

func codeOf2(err error) string {
	if c, ok := err.(codeError); ok {
		return string(c)
	}
	return ""
}

func TestRulesNext(t *testing.T) {
	g, _ := parseRules("")
	g.Rules["away_open"] = ruleState{On: true, Number: 7}
	g.Rules["away_delete"] = ruleState{On: true, Number: 30}
	g.Rules["empty_delete"] = ruleState{On: true, Number: 24}
	g.Rules["protect_rich"] = ruleState{On: true, Number: 1000}
	const day = secondsInDay
	for _, c := range []struct {
		name string
		c    awayCompany
		rule string
		in   int64
	}{
		{"played", awayCompany{busy: true}, "", 0},
		{"protected", awayCompany{idle: 99 * day, protected: true}, "", 0},
		{"soon open", awayCompany{idle: 6 * day, vehicles: 1}, "away_open", day},
		{"open now", awayCompany{idle: 8 * day, vehicles: 1}, "away_open", 0},
		{"already open", awayCompany{idle: 8 * day, vehicles: 1, open: true}, "away_delete", 22 * day},
		{"empty", awayCompany{idle: day}, "empty_delete", 0},
		{"rich", awayCompany{idle: 90 * day, value: 1000, open: true}, "", 0},
	} {
		if rule, in := g.next(c.c); rule != c.rule || in != c.in {
			t.Errorf("%s: %s %d", c.name, rule, in)
		}
	}
}

func TestRulesPlaces(t *testing.T) {
	g, _ := parseRules("")
	all := map[int]awayCompany{1: {idle: 3 * secondsInDay}, 2: {idle: 5 * secondsInDay}, 3: {idle: 9 * secondsInDay, protected: true}}
	if g.longestAway(all, 3) != 0 {
		t.Error("the rule is off")
	}
	g.Rules["full_open"] = ruleState{On: true, Number: 2}
	if id := g.longestAway(all, 4); id != 0 {
		t.Errorf("there is a place: %d", id)
	}
	if id := g.longestAway(all, 3); id != 2 {
		t.Errorf("longest away: %d", id)
	}
	all[1] = awayCompany{open: true}
	if id := g.longestAway(all, 3); id != 0 {
		t.Errorf("one waits already: %d", id)
	}
}

func TestRude(t *testing.T) {
	for text, want := range map[string]bool{"you Idiot!": true, "idiotic": false, "debilní nápad": true, "class": false, "go to hell now": true, "": false} {
		if rude(text, "idiot, debil*, ass, go to hell, *") != want {
			t.Errorf("%q", text)
		}
	}
	for name, want := range map[string]bool{"Player": true, "player #2": true, "Player1": true, "Hráč": true, "PlayerOne": false, "Alice": false} {
		if standardName.MatchString(name) != want {
			t.Errorf("name %q", name)
		}
	}
}

func TestCommonRudeWords(t *testing.T) {
	g, err := parseRules(`{"lang":"cs","rules":{"bad_words":{"on":false,"number":2,"words":""}}}`)
	if err != nil {
		t.Fatal(err)
	}
	words := g.Rules["bad_words"].Words
	if len(words) > 1000 || g.check() != nil {
		t.Errorf("%d letters do not fit into the form", len(words))
	}
	for text, want := range map[string]bool{"ty kurvo": true, "Čuráku!": true, "DEBILE": true, "píčo": true, "what the fuck": true, "Scheiße": true,
		"die Kurve ist eng": false, "Kundera": false, "Picard Transport": false, "vlak do Montenegro": false, "class assets, Jeb": false, "ahoj, pekna trat": false} {
		if rude(text, words) != want {
			t.Errorf("%q", text)
		}
	}
	g, _ = parseRules(`{"rules":{"bad_words":{"on":true,"words":"own"}}}`)
	if g.Rules["bad_words"].Words != "own" {
		t.Error("own words were replaced")
	}
}

func TestUsesRules(t *testing.T) {
	if usesRules(&msgRule{Texts: []string{"Hello"}}) || !usesRules(&msgRule{Texts: []string{"Hello", "a\n{rules}"}}) {
		t.Error("rules in a message")
	}
}

func TestCompact(t *testing.T) {
	look := [][]msgPiece{single("picture", "", "m"), single("{text}", "", "b")}
	if got := compact(look, "short"); len(got) != 2 {
		t.Error("a short text keeps its look")
	}
	if got := compact(look, strings.Repeat("A rule of the server that is quite long, more than one line.\n", 14)); len(got) != 1 || got[0][0].Font != "" {
		t.Errorf("long: %v", got)
	}
}

func TestWarnings(t *testing.T) {
	at := time.Now()
	w := &warnings{}
	for i, c := range []struct {
		after time.Duration
		over  bool
	}{{0, false}, {59 * time.Minute, false}, {60 * time.Minute, false}, {time.Minute, false}, {59 * time.Minute, true}} {
		at = at.Add(c.after)
		if w.add(at, 2, 60) != c.over {
			t.Errorf("offence %d: count %d", i, w.Count)
		}
	}
	w = &warnings{}
	if w.add(at, 1, -1) || !w.add(at.AddDate(1, 0, 0), 1, -1) {
		t.Error("never")
	}
	g, _ := parseRules(`{"rules":{"bad_words":{"on":true,"number":2,"words":"x"},"flood":{"on":true,"number":6,"forget":-1},"fair":{"on":true,"forget":5}}}`)
	if err := g.check(); err != nil || g.Rules["bad_words"].Forget != 60 || g.Rules["flood"].Forget != -1 || g.Rules["fair"].Forget != 0 {
		t.Error(err, g.Rules["bad_words"], g.Rules["flood"], g.Rules["fair"])
	}
	g.Rules["flood"] = ruleState{Number: 6, Forget: -2}
	if g.check() == nil {
		t.Error("a wrong time was accepted")
	}
}
