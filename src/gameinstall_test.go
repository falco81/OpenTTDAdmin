package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIniSet(t *testing.T) {
	in := "\n[a]\nx = 1\ny =\n\n[b]\nx = 2\n"
	for _, c := range [][4]string{
		{"b", "x", "3", "\n[a]\nx = 1\ny =\n\n[b]\nx = 3\n"},
		{"a", "y", "4", "\n[a]\nx = 1\ny = 4\n\n[b]\nx = 2\n"},
		{"a", "z", "", "\n[a]\nz =\nx = 1\ny =\n\n[b]\nx = 2\n"},
		{"c", "x", "5", "[a]\nx = 1\ny =\n\n[b]\nx = 2\n\n[c]\nx = 5\n"},
	} {
		if got := iniSet(in, c[0], c[1], c[2]); got != c[3] {
			t.Errorf("%s.%s: %q", c[0], c[1], got)
		}
	}
	if got := iniSet("", "network", "p", "1"); got != "[network]\np = 1\n" {
		t.Errorf("empty: %q", got)
	}
}

func TestConfigured(t *testing.T) {
	g := defaultSetup()
	g.Name, g.Password, g.Public = `Můj "server"`, "tajné", true
	if !g.valid() {
		t.Fatal("a good choice was refused")
	}
	f := configured(map[string]string{"openttd.cfg": "[network]\nserver_port = 1\n\n[game_scripts]\nnone = \n\n[version]\nini_version = 8\n", "private.cfg": "", "secrets.cfg": "[network]\nadmin_password = \n"},
		g, &Config{GameAddr: "127.0.0.1:4000", AdminAddr: "127.0.0.1:4001"}, "abc")
	for file, want := range map[string][]string{
		"openttd.cfg": {"server_port = 4000\n", "server_admin_port = 4001\n", "server_game_type = public\n", "[game_scripts]\nOpenTTDAdmin =\n", "autosave_on_exit = true\n", "map_x = 9\n"},
		"private.cfg": {`server_name = "Můj "server""`}, "secrets.cfg": {`server_password = "tajné"`, "admin_password = abc\n"},
	} {
		for _, w := range want {
			if !strings.Contains(f[file], w) {
				t.Errorf("%s has no %q:\n%s", file, w, f[file])
			}
		}
	}
	if strings.Contains(f["openttd.cfg"], "none") {
		t.Error("the empty script is still there")
	}
}

func TestSetupFile(t *testing.T) {
	cfg := &Config{OpenTTDDir: t.TempDir()}
	if !gameMissing(cfg) {
		t.Error("the game is not missing")
	}
	g := defaultSetup()
	g.Name, g.Password = "One", "secret"
	if err := g.write(cfg); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(setupFile(cfg)); fi.Mode().Perm() != 0600 {
		t.Error("others can read the password")
	}
	if got := readSetup(cfg); got != g {
		t.Errorf("%+v", got)
	}
	if got := readSetup(cfg); got != defaultSetup() {
		t.Error("the password stayed on the disk")
	}
	for _, bad := range []func(*gameSetup){func(g *gameSetup) { g.Name = "" }, func(g *gameSetup) { g.Name = "a\nb = 1" }, func(g *gameSetup) { g.Password = strings.Repeat("x", 33) }, func(g *gameSetup) { g.MapX = 13 }, func(g *gameSetup) { g.Climate = "x\ny" }} {
		b := defaultSetup()
		if bad(&b); b.valid() {
			t.Errorf("accepted %+v", b)
		}
	}
	os.WriteFile(filepath.Join(cfg.OpenTTDDir, "openttd"), nil, 0755)
	if gameMissing(cfg) {
		t.Error("the game is there")
	}
}
