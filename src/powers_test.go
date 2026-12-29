package main

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func testRoles() *server {
	s := &server{}
	s.roles.use(append(standardRoles(), &roleDef{ID: "r1", Name: "Sponsor", Powers: []string{"money", "towns"}}, &roleDef{ID: "r2", Name: "Helper", Commands: true, Powers: []string{}}))
	s.roles.keys = map[string]string{"A": "r1", "B": roleAdmin, "C": "r2", "D": "gone"}
	s.roles.own = map[string]map[string]bool{"A": {"money": false, "safe": true}, "E": {"ads": true}}
	return s
}

func TestPowersOf(t *testing.T) {
	s := testRoles()
	for key, want := range map[string]string{"A": "safe towns", "B": "", "D": "", "E": "ads", "": ""} {
		if got := strings.Join(s.powersOf(key), " "); got != want {
			t.Errorf("%q has %q instead of %q", key, got, want)
		}
	}
	if !s.free("B") || s.free("A") || s.free("C") || s.free("D") || !s.mayCommand("C") || s.mayCommand("A") {
		t.Error("the rights of roles are wrong")
	}
	if !s.anyPower("safe") || s.anyPower("engines") {
		t.Error("anyPower is wrong")
	}
}

func TestCompanyPowers(t *testing.T) {
	s := testRoles()
	snap := Snapshot{Companies: []Company{{ID: 1}, {ID: 2}, {ID: 3}, {ID: 4, AI: true}}, Clients: []Client{{ID: 5, Key: "E", Company: 1}, {ID: 6, Key: "A", Company: 1}, {ID: 7, Key: "A", Company: spectator}, {ID: 8, Key: "A", Company: 4}}}
	got := companyPowers(snap, map[int][]string{2: {"A"}, 3: {"E"}}, s.powersOf)
	if len(got) != 2 || strings.Join(got[1], " ") != "safe towns ads" || strings.Join(got[2], " ") != "safe" {
		t.Errorf("wrong powers: %v", got)
	}
}

func TestHelpedCompanies(t *testing.T) {
	var p powers
	snap := Snapshot{Game: GameInfo{Seed: 9, Powers: true}, Companies: []Company{{ID: 1, Founded: 1950}, {ID: 2, Founded: 1950}}}
	p.set(snap, map[int][]string{1: {"money"}, 2: {"safe"}})
	p.set(snap, map[int][]string{2: {"safe"}})
	if _, helped := p.of(1, "9/1950"); !helped {
		t.Error("the money of a company is forgotten at once")
	}
	if list, helped := p.of(2, "9/1950"); helped || !slices.Equal(list, []string{"safe"}) {
		t.Error("safety is no advantage in a contest")
	}
	run := contestRun{Firms: map[string]*contestFirm{}}
	run.update(Snapshot{Companies: []Company{{ID: 1, Founded: 1950, Value: 5, helped: true}, {ID: 2, Founded: 1950, Value: 1}}})
	run.update(Snapshot{Companies: []Company{{ID: 1, Founded: 1950, Value: 500}, {ID: 2, Founded: 1950, Value: 3}}})
	if list := run.ranking(); len(list) != 1 || list[0].ID != 2 {
		t.Errorf("a company with powers takes part: %v", list)
	}
	if v := richest(Snapshot{Companies: []Company{{Value: 900, helped: true}, {Value: 7}}}); v != 7 {
		t.Errorf("richest is %d", v)
	}
	g, _ := parseRules("")
	r := g.Rules["away_delete"]
	r.On = true
	g.Rules["away_delete"] = r
	if rule, _ := g.next(awayCompany{idle: 99 * secondsInDay, vehicles: 1, safe: true}); rule != "" {
		t.Error("a rule touches an invincible company")
	}
}

func TestShownWarnings(t *testing.T) {
	now := time.Now()
	g, _ := parseRules("")
	for _, k := range []string{"bad_words", banRule} {
		r := g.Rules[k]
		r.On, r.Forget, r.Within = true, 0, 0
		if r.Number = 2; k == banRule {
			r.Number = 3
		}
		g.Rules[k] = r
	}
	r := &rules{warned: map[string]*warnings{"bad_words K": {Rule: "bad_words", Who: "K", Count: 5, Last: now}, "flood K": {Rule: "flood", Who: "K", Count: 1, Last: now}}}
	r.penal.Strikes = map[string][]time.Time{"K": {now, now, now, now}}
	r.set = g
	list := r.warningsNow()["K"]
	for _, w := range list {
		switch w.Rule {
		case "bad_words": // the limit was lowered
			if w.Count != 2 || w.Of != 2 || w.Until != nil {
				t.Errorf("wrong: %+v", w)
			}
		case banRule: // never forgotten, and the next one brings the ban
			if w.Count != 2 || w.Of != 3 || w.Until != nil {
				t.Errorf("wrong: %+v", w)
			}
		default:
			t.Errorf("a rule that is off warns: %+v", w)
		}
	}
	if len(list) != 2 {
		t.Errorf("%d warnings", len(list))
	}
}
