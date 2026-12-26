package main

import (
	"strings"
	"testing"
	"time"
)

func TestStrikes(t *testing.T) {
	p := penalties{Strikes: map[string][]time.Time{}}
	s := ruleState{On: true, Number: 3, Within: 30, Length: 30}
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	c := Client{Key: "K", Name: "Bob", IP: "192.0.2.1"}
	for _, day := range []int{0, 1, 31, 40} { // the first two are forgotten one after another
		if b := p.strike(c, "flood", s, at.AddDate(0, 0, day)); (b != nil) != false && day != 40 {
			t.Fatalf("day %d: banned", day)
		} else if day == 40 && b != nil {
			t.Fatal("old disconnections counted")
		}
	}
	b := p.strike(c, "flood", s, at.AddDate(0, 0, 41))
	if b == nil || !b.Until.Equal(at.AddDate(0, 0, 71)) || len(p.Strikes) != 0 || len(p.Bans) != 1 {
		t.Fatalf("%+v %+v", b, p)
	}
	s.Number, s.Length = 1, -1
	if b := p.strike(c, "flood", s, at); b == nil || b.Until != nil || len(p.Bans) != 1 {
		t.Error("ban for good")
	}
}

func TestBanRule(t *testing.T) {
	g, _ := parseRules(`{"lang":"cs","rules":{"auto_ban":{"on":true,"number":3}}}`)
	if strings.Contains(g.text(), "ban") {
		t.Error("the rule means nothing alone")
	}
	bad := g.Rules["bad_words"]
	bad.On = true
	g.Rules["bad_words"] = bad
	if err := g.check(); err != nil || !strings.Contains(g.text(), "3× za 30 dní, dostane ban na 30 dní.") {
		t.Error(err, g.text())
	}
	x := g.Rules["auto_ban"]
	x.Length, g.Lang = -1, "en"
	g.Rules["auto_ban"] = x
	if err := g.check(); err != nil || !strings.Contains(g.text(), "within 30 days is banned for good.") {
		t.Error(err, g.text())
	}
	x.Counts = []string{"spectators", "real_name", "nonsense"}
	g.Rules["auto_ban"] = x
	if err := g.check(); err != nil || strings.Contains(g.text(), "banned") {
		t.Error("none of the chosen rules is on", err, g.text())
	}
	for _, k := range []string{"real_name", "spectators"} {
		g.Rules[k] = ruleState{On: true, Number: 5}
	}
	if !strings.Contains(g.text(), "disconnected for the name Player or only watching 3×") {
		t.Error(g.text())
	}
	x.Counts = []string{}
	g.Rules["auto_ban"] = x
	if g.check() == nil {
		t.Error("nothing to count")
	}
	x.Counts = []string{"flood"}
	x.Length = -5
	g.Rules["auto_ban"] = x
	if g.check() == nil {
		t.Error("a wrong length was accepted")
	}
}
