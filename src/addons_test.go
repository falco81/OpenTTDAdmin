package main

import (
	"archive/tar"
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestScriptsInConfiguration(t *testing.T) {
	cfg := []byte("[misc]\nx = 1\n\n[ai_players]\nOld = \nnone = \n\n[game_scripts]\nOpenTTDAdmin = \n\n[difficulty]\nmax_no_competitors = 2\n")
	if l := configScripts(cfg, "ai_players"); len(l) != 2 || l[0].Name != "Old" || l[1].Name != noScript {
		t.Fatal(l)
	}
	n := nextScripts{AI: []usedScript{{Name: "A B", Settings: "x=1,y=-2"}, {Name: "C"}}, Interval: 5, GS: &usedScript{Name: "Goals"}}
	out := n.write(cfg)
	l := configScripts(out, "ai_players")
	if len(l) != 15 || l[0] != (usedScript{Name: "A B", Settings: "x=1,y=-2"}) || l[1].Name != "C" || l[2].Name != "A B" {
		t.Fatalf("%v\n%s", l, out)
	}
	if l := configScripts(out, "game_scripts"); len(l) != 1 || l[0].Name != "Goals" {
		t.Fatal(l)
	}
	for _, want := range []string{"max_no_competitors = 2", "competitors_interval = 5", "ai_in_multiplayer = true", "[misc]\nx = 1"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("%s is missing in\n%s", want, out)
		}
	}
	none := (&nextScripts{}).write(out)
	if len(configScripts(none, "ai_players")) != 0 || !strings.Contains(string(none), "max_no_competitors = 0") || configScripts(none, "game_scripts")[0].Name != noScript {
		t.Fatalf("%s", none)
	}
}

func TestScriptSettings(t *testing.T) {
	s := scriptInfo{Settings: []scriptSetting{{Name: "speed", Min: 1, Max: 5}, {Name: "fly", Max: 1}}}
	if v, err := s.settings("speed=3,gone=9,fly=1"); err != nil || v != "speed=3,fly=1" {
		t.Error(v, err)
	}
	for _, bad := range []string{"speed=6", "speed", "speed=1\" x", "speed=99999999999"} {
		if v, err := s.settings(bad); err == nil {
			t.Error("accepted", bad, v)
		}
	}
}

func TestAddonSorting(t *testing.T) {
	for _, c := range []struct{ kind, name, text, tags, want string }{
		{"ai", "AdmiralAI", "", "bus truck aircraft", "mixed"}, {"ai", "WrightAI", "Builds airports", "", "aircraft"}, {"ai", "ShipAI", "uses ferries", "", "ships"},
		{"gs", "City Builder", "Reach the goal", "", "growth"}, {"gs", "NoCarGoal", "", "goal", "goals"}, {"gs", "X", "", "", "other"},
		{"scenario", "Europe", "", "sub-arctic square", "arctic"}, {"heightmap", "Alps", "", "very-flat temperate", "temperate"}, {"heightmap", "Plain", "", "very-flat", "flat"},
	} {
		if got, _ := sorted(c.kind, c.name, c.text, strings.Fields(c.tags)); got != c.want {
			t.Errorf("%s: %s, expected %s", c.name, got, c.want)
		}
	}
	x := catalogueItem{kind: 5, Type: "scenario", Tags: []string{"europe", "square", "huge", "hilly", "czechia"}}
	if x.sortOut(); !slices.Equal(x.Regions, []string{"europe", "czechia"}) {
		t.Error(x.Regions)
	}
	if y := (catalogueItem{kind: 3, Type: "ai", ID: "41444D4C"}); true {
		if y.sortOut(); y.rank > 100 {
			t.Error("a known script was not recognized")
		}
	}
}

func TestAddonUpdates(t *testing.T) {
	list := []*catalogueItem{{ID: "1", MD5: "b", Type: "ai"}, {ID: "2", MD5: "a", Type: "ai"}, {ID: "3", MD5: "a", Type: "ai"}}
	u := addonUpdates(list, []*addonFile{{Type: "ai", ID: "1", MD5: "a"}, {Type: "ai", ID: "2", MD5: "a"}, {Type: "gs", ID: "3", MD5: "z"}}, "ai")
	if len(u) != 1 || u[0].ID != "1" || u[0].Type != "ai" {
		t.Error(u)
	}
}

func testBMP(w, h int) []byte {
	line := (w*24 + 31) / 32 * 4
	b := make([]byte, 54+line*h)
	copy(b, "BM")
	for at, v := range map[int]int{10: 54, 14: 40, 18: w, 22: h} {
		binary.LittleEndian.PutUint32(b[at:], uint32(v))
	}
	b[28] = 24
	for x := range w { // the last line of the file is the top one
		copy(b[54+line*(h-1)+x*3:], []byte{200, 200, 200})
	}
	return b
}

func TestHeights(t *testing.T) {
	dir := t.TempDir()
	img := image.NewGray(image.Rect(0, 0, 300, 100))
	for x := range 300 {
		img.SetGray(x, 50, color.Gray{255})
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	p := filepath.Join(dir, "a.png")
	os.WriteFile(p, b.Bytes(), 0600)
	h, w, tall, err := readHeights(p)
	if err != nil || w != 300 || tall != 100 || h.GrayAt(5, 50).Y != 255 || h.GrayAt(5, 5).Y != 0 {
		t.Fatal(w, tall, err)
	}
	if s := fitted(relief(h, w, tall), 90, 90); s.Rect.Dx() != 90 || s.Rect.Dy() != 30 {
		t.Error(s.Rect)
	}
	p = filepath.Join(dir, "b.bmp")
	os.WriteFile(p, testBMP(7, 4), 0600)
	if h, w, tall, err = readHeights(p); err != nil || w != 7 || tall != 4 || h.GrayAt(6, 0).Y != 200 || h.GrayAt(6, 3).Y != 0 {
		t.Fatal(w, tall, err)
	}
	for _, bad := range [][]byte{nil, []byte("BM"), testBMP(7, 4)[:80]} {
		os.WriteFile(p, bad, 0600)
		if _, _, _, err := readHeights(p); err == nil {
			t.Error("a damaged picture was read")
		}
	}
	if o := heightDefault(&mapInfo{X: 1024, Y: 400}); o.X != 10 || o.Y != 9 || !o.valid() {
		t.Error(o)
	}
}

func TestMapFromPackage(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "x.tar")
	f, _ := os.Create(p)
	w := tar.NewWriter(f)
	for n, v := range map[string]string{"x/readme.txt": "no", "x/Map One.PNG": "yes"} {
		w.WriteHeader(&tar.Header{Name: n, Size: int64(len(v)), Mode: 0644, Typeflag: tar.TypeReg})
		w.Write([]byte(v))
	}
	w.Close()
	f.Close()
	out, err := unpackMap(p, "heightmap", filepath.Join(dir, "map"))
	b, _ := os.ReadFile(out)
	if err != nil || filepath.Base(out) != "map.png" || string(b) != "yes" {
		t.Fatal(out, err, string(b))
	}
	if _, err := unpackMap(p, "scenario", filepath.Join(dir, "map")); err == nil {
		t.Error("a package without a scenario was accepted")
	}
}
