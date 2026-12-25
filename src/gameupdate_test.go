package main

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestNewerGame(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"16.1", "16.0", true}, {"16.0", "16.0", false}, {"15.3", "16.0", false}, {"16.0.1", "16.0", true}, {"17.0", "16.10", true}, {"16.1", "20261225-master-gd8824c9258", false}, {"16.0-RC1", "15.3", false}} {
		if newerGame(c.a, c.b) != c.want {
			t.Errorf("newerGame(%s, %s) is wrong", c.a, c.b)
		}
	}
}

const manifestText = `name: stable
category: openttd
version: 16.0
date: 2026-12-19T12:22:00-00:00
base: openttd-16.0-
files:
- id: openttd-16.0-linux-generic-amd64.tar.xz
  size: 24123900
  md5sum: a7e552732e37f0c64ee33bc8b4877616
  sha256sum: a9d5e76a4fd202b1674640cba185dc42cb4032865e8c21da5d1ec931bc629edb
- id: openttd-16.0-macos-universal.dmg
  size: 14962648
  sha256sum: a8a248e06e91882862a1ece786f6fe8811c66c91ede94a62db2e107247e5e510
`

func TestManifest(t *testing.T) {
	r, err := parseManifest(manifestText, "16.0")
	if err != nil || r.Size != 24123900 || !strings.HasPrefix(r.SHA256, "a9d5e7") || r.Date != "2026-12-19" {
		t.Fatal(r, err)
	}
	for _, bad := range []string{strings.Replace(manifestText, "stable", "testing", 1), strings.Replace(manifestText, "linux-generic-amd64", "x", 1), ""} {
		if _, err := parseManifest(bad, "16.0"); err == nil {
			t.Error("a wrong manifest was accepted")
		}
	}
	if n := changesOf("## 16.x\n\n### 16.0 (2026-12-19)\n\n- one\n- two\n\n### 16.0-RC3 (x)\n- three", "16.0"); n != "- one\n- two" {
		t.Errorf("%q", n)
	}
}

func TestUntarGame(t *testing.T) {
	pack := func(name, link string) *bytes.Buffer {
		b := &bytes.Buffer{}
		w := tar.NewWriter(b)
		h := &tar.Header{Name: name, Mode: 0755, Size: 1}
		if link != "" {
			h.Typeflag, h.Linkname, h.Size = tar.TypeSymlink, link, 0
		}
		w.WriteHeader(h)
		if link == "" {
			w.Write([]byte("x"))
		}
		w.Close()
		return b
	}
	if f, err := untarGame(pack("top/lib/a.so", "a.so.1"), "top", t.TempDir()); err != nil || !slices.Equal(f, []string{"lib/a.so"}) {
		t.Fatal(f, err)
	}
	for _, c := range [][2]string{{"top/../x", ""}, {"/etc/x", ""}, {"other/x", ""}, {"top/openttd.cfg", ""}, {"top/save/a.sav", ""}, {"top/.x", ""}, {"top/lib", "/etc"}, {"top/lib", ".."}, {"top/lib", "../x"}} {
		if _, err := untarGame(pack(c[0], c[1]), "top", t.TempDir()); err == nil {
			t.Errorf("%v was accepted", c)
		}
	}
}

func TestSwap(t *testing.T) {
	dir := t.TempDir()
	work := filepath.Join(dir, "w")
	put := func(p, text string) {
		p = filepath.Join(dir, p)
		os.MkdirAll(filepath.Dir(p), 0755)
		os.WriteFile(p, []byte(text), 0644)
	}
	is := func(p, want string) {
		t.Helper()
		if b, _ := os.ReadFile(filepath.Join(dir, p)); string(b) != want {
			t.Errorf("%s has %q instead of %q", p, b, want)
		}
	}
	put("openttd", "old")
	put("game/mine", "mine")
	put("w/new/openttd", "new")
	put("w/new/game/added", "new")
	put("w/new/fresh/dir/added", "new")
	files := []string{"openttd", "game/added", "fresh/dir/added"}
	s := &swap{dir: dir, work: work, Files: files}
	if err := s.run(); err != nil {
		t.Fatal(err)
	}
	is("openttd", "new")
	is("game/added", "new")
	is("game/mine", "mine")
	if r := readSwap(dir, work); r == nil || !r.Ready || !slices.Equal(r.Files, files) {
		t.Fatal(r)
	}
	for i := 0; i < 2; i++ { // twice, as after an interruption
		if err := s.undo(); err != nil {
			t.Fatal(err)
		}
		is("openttd", "old")
		is("game/added", "")
		is("game/mine", "mine")
	}

	// Interrupted between moving the old file away and the new one in.
	put("w2/new/openttd", "new")
	s = &swap{dir: dir, work: filepath.Join(dir, "w2"), Files: files[:1]}
	os.MkdirAll(filepath.Join(dir, "w2/old"), 0755)
	os.Rename(filepath.Join(dir, "openttd"), filepath.Join(dir, "w2/old/openttd"))
	if err := s.undo(); err != nil {
		t.Fatal(err)
	}
	is("openttd", "old")
}

func TestBackupGame(t *testing.T) {
	cfg := &Config{OpenTTDDir: t.TempDir()}
	for _, f := range []string{"openttd", "openttd.cfg", "start.sh", "other"} {
		os.WriteFile(filepath.Join(cfg.OpenTTDDir, f), []byte(f), 0600)
	}
	os.Symlink("openttd", filepath.Join(cfg.OpenTTDDir, "link"))
	files := []string{"openttd", "link", "missing"}
	p, err := backupGame(cfg, "16.0", files)
	if err != nil {
		t.Fatal(err)
	}
	want, err := writeArchive(p+"2", cfg.OpenTTDDir, []string{"openttd.cfg", "start.sh", "openttd", "link"})
	if err != nil {
		t.Fatal(err)
	}
	if err := checkArchive(p, want); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	os.WriteFile(p, b[:len(b)-20], 0600)
	if checkArchive(p, want) == nil {
		t.Error("a damaged backup was accepted")
	}
}

func TestSameGame(t *testing.T) {
	a := GameInfo{Seed: 1, MapX: 64, MapY: 64, Date: "1990-05-01"}
	b := a
	b.Date = "1990-05-02"
	if !sameGame(a, a) || !sameGame(a, b) || sameGame(b, a) {
		t.Error("dates are compared wrongly")
	}
	if b.Seed = 2; sameGame(a, b) {
		t.Error("another map was accepted")
	}
	a.Date, b.Seed, b.Date = "9999-12-31", 1, "10000-01-01"
	if !sameGame(a, b) || sameGame(b, a) {
		t.Error("long years are compared wrongly")
	}
}

func TestCheckPlan(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC) // a Friday
	day := &checkPlan{Every: "day", Time: "13:00"}
	if l := day.last(now); l.Day() != 24 || l.Hour() != 13 {
		t.Error(l)
	}
	week := &checkPlan{Every: "week", Day: 5, Time: "12:00"}
	if l := week.last(now); !l.Equal(now) {
		t.Error(l)
	}
	if week.Day = 6; week.last(now).Day() != 19 {
		t.Error(week.last(now))
	}
	day.Since = now
	if day.due(now, nil) || !day.due(now.Add(2*time.Hour), nil) {
		t.Error("a new plan must start with its next moment")
	}
	later := now.Add(3 * time.Hour)
	if day.due(later, &found{Time: now.Add(time.Hour)}) || day.due(later, &found{Time: later.Add(-time.Minute), Error: "x"}) || !day.due(later, &found{Time: later.Add(-61 * time.Minute), Error: "x"}) {
		t.Error("repeated checks are wrong")
	}
	if (&checkPlan{Every: "off", Time: "13:00"}).due(later, nil) || (&checkPlan{Every: "day", Time: "25:00"}).valid() {
		t.Error("off or a wrong time is not respected")
	}
}
