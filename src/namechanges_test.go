package main

import (
	"fmt"
	"testing"
	"time"
)

func TestNameChanges(t *testing.T) {
	w, now := &nameWatch{}, time.Now()
	c := Client{ID: 5, Key: "K"}
	step := func(id uint32, name string, joined, want bool) {
		t.Helper()
		now = now.Add(time.Second)
		c.ID = id
		if got := w.change(c, name, joined, now, 10*time.Minute, 3); got != want {
			t.Errorf("%s: %v", name, got)
		}
	}
	step(5, "A", true, false)
	step(5, "A", true, false)
	step(5, "B", false, false)
	w.given(`client_name 5 "[Mod] Server name"`, (&badges{Tags: standardBadges()}).bare)
	step(5, "Server name", false, false) // not by the player
	step(5, "C", false, false)
	w.tidy(map[uint32]bool{}, now)
	step(6, "C", true, false) // comes back with the same name
	step(7, "D", true, false) // and with another one
	step(7, "E", false, true)
	step(7, "F", false, true)
	now = now.Add(10 * time.Minute)
	step(7, "G", false, false)
	other := Client{ID: 9, Key: "L"}
	for i := range 3 {
		if w.change(other, fmt.Sprint(i), i == 0, now, time.Minute, 2) {
			t.Error("another player")
		}
	}
	g, err := parseRules(`{"rules":{"name_changes":{"on":true,"number":3}}}`)
	if err != nil || g.Rules[nameChanges].Window != changesMinutes || g.warnsBefore(nameChanges) != 1 || g.check() != nil {
		t.Error(err, g.Rules[nameChanges])
	}
	if s := ruleDefOf(nameChanges).sentence(g.Rules[nameChanges], "cs"); s != "Neměň si jméno pořád dokola. Víc než 3× za 10 minut znamená upozornění a pak odpojení." {
		t.Error(s)
	}
	g.Rules[nameChanges] = ruleState{Number: 3, Window: 5000}
	if g.check() == nil {
		t.Error("a wrong time was accepted")
	}
}
