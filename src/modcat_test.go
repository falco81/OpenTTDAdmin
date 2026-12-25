package main

import (
	"slices"
	"testing"
)

func TestCatalogueOrder(t *testing.T) {
	item := func(id, name, text string, size uint32, tags ...string) *catalogueItem {
		c := &catalogueItem{ID: id, MD5: id, Name: name, Text: text, Size: size, Tags: tags}
		c.sortOut()
		return c
	}
	list := []*catalogueItem{
		item("00000001", "(OLD) Trains", "", 1, "8bpp", "train"),
		item("00000002", "zebra", "about a horse", 5, "train", "czechia"),
		item("43411223", "Iron Horse 4", "", 9, "train", "england"),
		item("00000003", "Bridge", "", 2, "bridge", "czechia"),
	}
	names := func(q catalogueQuery) (out []string) {
		l, _, _ := q.pick(list)
		for _, c := range l {
			out = append(out, c.Name)
		}
		return out
	}
	for _, x := range []struct {
		q    catalogueQuery
		want []string
	}{
		{catalogueQuery{}, []string{"Iron Horse 4", "Bridge", "zebra"}},
		{catalogueQuery{Kind: "known"}, []string{"Iron Horse 4"}},
		{catalogueQuery{Kind: "trains", Old: true}, []string{"Iron Horse 4", "(OLD) Trains", "zebra"}},
		{catalogueQuery{Region: "czechia", By: "size"}, []string{"Bridge", "zebra"}},
		{catalogueQuery{Words: []string{"horse"}, By: "name"}, []string{"Iron Horse 4", "zebra"}},
	} {
		if got := names(x.q); !slices.Equal(got, x.want) {
			t.Errorf("%+v: %v, want %v", x.q, got, x.want)
		}
	}
	_, kinds, regions := (&catalogueQuery{Region: "czechia"}).pick(list)
	if kinds["trains"] != 1 || kinds["all"] != 2 || kinds["known"] != 0 || regions["england"] != 1 {
		t.Error(kinds, regions)
	}
}

func TestUseMods(t *testing.T) {
	mod := func(id, sum string, p ...uint32) gameMod { return gameMod{ID: id, MD5: sum, Params: p} }
	have := []gameMod{mod("A", "1", 5, 6), mod("B", "1")}
	ids := func(l []gameMod) (s string) {
		for _, m := range l {
			s += m.ID + m.MD5 + " "
		}
		return s
	}
	for _, x := range []struct {
		roots, needs []gameMod
		replace      bool
		want         string
		changed      bool
	}{
		{[]gameMod{mod("A", "2")}, nil, true, "A2 B1 ", true},
		{[]gameMod{mod("C", "1")}, []gameMod{mod("D", "1")}, true, "A1 B1 ", false},
		{[]gameMod{mod("C", "1")}, []gameMod{mod("D", "1"), mod("B", "2")}, false, "A1 B2 D1 C1 ", true},
		{[]gameMod{mod("A", "2")}, []gameMod{mod("D", "1")}, true, "D1 A2 B1 ", true},
		{[]gameMod{mod("A", "1")}, nil, false, "A1 B1 ", false},
	} {
		got, changed := useMods(have, x.roots, x.needs, x.replace)
		if ids(got) != x.want || changed != x.changed {
			t.Errorf("%s: %s %v, want %s", ids(x.roots), ids(got), changed, x.want)
		}
		for _, m := range got {
			if m.ID == "A" && !slices.Equal(m.Params, []uint32{5, 6}) {
				t.Error("settings were lost", m)
			}
		}
	}
	if ids(have) != "A1 B1 " {
		t.Error("the original list was changed")
	}
}

func TestModUpdates(t *testing.T) {
	files := []*modFile{{ID: "A", MD5: "1"}, {ID: "B", MD5: "1"}, {ID: "B", MD5: "2"}, {ID: "C", MD5: "1"}, {ID: "D", MD5: "1"}}
	official := map[string]bool{"A|1": true, "B|1": true, "B|2": true, "C|1": true}
	list := []*catalogueItem{{ID: "A", MD5: "2"}, {ID: "B", MD5: "2"}, {ID: "D", MD5: "2"}}
	if u := modUpdates(list, files, official); len(u) != 1 || u[0].ID != "A" {
		t.Error("updates:", u)
	}
	if u := unfitMods(list, files, official); !slices.Equal(u, []string{"C"}) {
		t.Error("not for this version:", u)
	}
}
