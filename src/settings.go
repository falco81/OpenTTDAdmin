package main

import (
	"bufio"
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

func urlEscape(s string) string { return url.QueryEscape(s) }

type settingMeta struct {
	Name    string   `json:"name"`
	Type    string   `json:"type"`
	Min     int64    `json:"min"`
	Max     int64    `json:"max"`
	Names   []string `json:"names"`
	Scope   string   `json:"scope"`
	Newgame bool     `json:"newgame"`
	Locked  bool     `json:"locked"`
}

func (s *server) loadMeta() error {
	b, err := os.ReadFile(filepath.Join(s.cfg.WebDir, "settings.json"))
	if err != nil {
		return err
	}
	var d struct{ Settings []settingMeta }
	if err := json.Unmarshal(b, &d); err != nil {
		return err
	}
	s.meta = map[string]settingMeta{}
	for _, m := range d.Settings {
		s.meta[m.Name] = m
	}
	return nil
}

// secret settings are writable but never sent to the browser or stored in clear text.
func secret(name string) bool { return strings.HasSuffix(name, "_password") }

// secrets lists the hidden values of the server and whether the web may change them.
var secrets = map[string]struct {
	key    string
	change string // console command
}{
	"server":  {"server_password", "setting network.server_password"},
	"console": {"rcon_password", "setting network.rcon_password"},
	"admin":   {"admin_password", ""},
	"invite":  {"server_invite_code", ""},
}

func (s *server) getSecret(w http.ResponseWriter, r *http.Request, a *Admin) {
	name := r.URL.Query().Get("name")
	d, ok := secrets[name]
	if !ok {
		fail(w, http.StatusBadRequest, "bad_request")
		return
	}
	v, err := s.cfg.gameSecret(d.key)
	if err != nil {
		oops(w, err)
		return
	}
	s.log(a, "show_secret", "%s", d.key)
	reply(w, map[string]string{"value": v})
}

func (s *server) postSecret(w http.ResponseWriter, r *http.Request, a *Admin) {
	var in struct{ Name, Value, Repeat string }
	if !readJSON(w, r, &in) {
		return
	}
	d, ok := secrets[in.Name]
	if !ok || d.change == "" {
		fail(w, http.StatusBadRequest, "bad_request")
		return
	}
	if in.Value != in.Repeat {
		fail(w, http.StatusBadRequest, "passwords_differ")
		return
	}
	// The game cuts passwords after 32 characters.
	if len(in.Value) > 32 || in.Value != strings.TrimSpace(in.Value) || strings.ContainsAny(in.Value, "\"\\\r\n\x00") || in.Value == "*" {
		fail(w, http.StatusBadRequest, "bad_game_password")
		return
	}
	out, err := s.game.rcon(r.Context(), d.change+" "+quote(in.Value))
	if err != nil {
		oops(w, err)
		return
	}
	if t := strings.Join(out, "\n"); errorLine.MatchString(t) {
		failDetail(w, http.StatusConflict, "refused", t)
		return
	}
	if _, err := s.game.rcon(r.Context(), "saveconfig"); err != nil {
		oops(w, err)
		return
	}
	if v, err := s.cfg.gameSecret(d.key); err != nil || v != in.Value {
		failDetail(w, http.StatusConflict, "not_applied", "")
		return
	}
	s.log(a, "change_secret", "%s", d.key)
	reply(w, map[string]bool{"ok": true})
}

var settingLine = regexp.MustCompile(`^(\S+) = (.*)$`)

func unquote(v string) string {
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		v = strings.ReplaceAll(v[1:len(v)-1], `\"`, `"`)
	}
	return v
}

func (s *server) currentSettings(ctx context.Context) (map[string]string, error) {
	out, err := s.game.rcon(ctx, "list_settings")
	if err != nil {
		return nil, err
	}
	v := map[string]string{}
	for _, l := range out {
		m := settingLine.FindStringSubmatch(l)
		if m == nil {
			if n, ok := strings.CutSuffix(l, " ="); ok {
				m = []string{"", n, ""}
			} else {
				continue
			}
		}
		if _, ok := s.meta[m[1]]; ok {
			v[m[1]] = unquote(m[2])
		}
	}
	return v, nil
}

// newGameSettings reads the values used for the next new game from openttd.cfg.
func (s *server) newGameSettings() map[string]string {
	v := map[string]string{}
	f, err := os.Open(filepath.Join(s.cfg.OpenTTDDir, "openttd.cfg"))
	if err != nil {
		return v
	}
	defer f.Close()
	sec, sc := "", bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(l, "[") && strings.HasSuffix(l, "]") {
			sec = l[1 : len(l)-1]
			continue
		}
		if k, val, ok := strings.Cut(l, "="); ok {
			n := sec + "." + strings.TrimSpace(k)
			if m, ok := s.meta[n]; ok && m.Scope == "game" {
				v[n] = unquote(strings.TrimSpace(val))
			}
		}
	}
	return v
}

func (s *server) getSettings(w http.ResponseWriter, r *http.Request, _ *Admin) {
	cur, err := s.currentSettings(r.Context())
	if err != nil {
		oops(w, err)
		return
	}
	next := s.newGameSettings()
	for n := range cur {
		if secret(n) {
			if cur[n] != "" {
				cur[n] = "********"
			}
		}
	}
	man, err := s.db.managed()
	if err != nil {
		oops(w, err)
		return
	}
	names := []string{}
	for n := range man {
		names = append(names, n)
	}
	reply(w, map[string]any{"current": cur, "next": next, "managed": names})
}

func (m settingMeta) check(v string) bool {
	switch m.Type {
	case "bool":
		return v == "true" || v == "false"
	case "enum":
		for _, n := range m.Names {
			if n == v {
				return true
			}
		}
		return false
	case "int":
		n, err := strconv.ParseInt(v, 10, 64)
		return err == nil && (n >= m.Min && n <= m.Max)
	}
	return len(v) <= 200 && !strings.ContainsAny(v, "\r\n\x00")
}

func (s *server) postSetting(w http.ResponseWriter, r *http.Request, a *Admin) {
	var in struct {
		Name, Value string
		Target      string // current, next or release
	}
	if !readJSON(w, r, &in) {
		return
	}
	m, ok := s.meta[in.Name]
	if !ok {
		fail(w, http.StatusBadRequest, "unknown_setting")
		return
	}
	if in.Target == "release" {
		if _, err := s.db.db.Exec(`DELETE FROM game_settings WHERE name=?`, in.Name); err != nil {
			oops(w, err)
			return
		}
		s.log(a, "release_setting", "%s", in.Name)
		reply(w, map[string]bool{"ok": true})
		return
	}
	if !m.check(in.Value) {
		fail(w, http.StatusBadRequest, "bad_value")
		return
	}
	if m.Newgame && in.Target != "next" {
		fail(w, http.StatusBadRequest, "newgame_only")
		return
	}
	cmd := "setting"
	if in.Target == "next" {
		if m.Scope != "game" {
			fail(w, http.StatusBadRequest, "bad_request")
			return
		}
		cmd = "setting_newgame"
	}
	out, err := s.game.rcon(r.Context(), cmd+" "+in.Name+" "+quote(in.Value))
	if err != nil {
		oops(w, err)
		return
	}
	if t := strings.Join(out, "\n"); errorLine.MatchString(t) {
		failDetail(w, http.StatusConflict, "refused", t)
		return
	}
	shown := in.Value
	if secret(in.Name) {
		shown = "********"
	}
	if in.Target != "next" {
		// Changes are executed as network commands, so give the game a moment.
		got, ok := "", false
		for i := 0; i < 10 && !ok; i++ {
			if got, ok, err = s.readSetting(r.Context(), in.Name, in.Value); err != nil {
				oops(w, err)
				return
			}
			if !ok {
				time.Sleep(200 * time.Millisecond)
			}
		}
		if !ok {
			failDetail(w, http.StatusConflict, "not_applied", got)
			return
		}
		if !secret(in.Name) {
			if err := s.db.setManaged(in.Name, in.Value, a.Name); err != nil {
				oops(w, err)
				return
			}
		}
	}
	s.game.rcon(r.Context(), "saveconfig")
	s.log(a, "setting", "%s = %s (%s)", in.Name, shown, map[bool]string{true: "new games", false: "current"}[in.Target == "next"])
	s.hub.broadcast("setting", map[string]string{"name": in.Name})
	reply(w, map[string]bool{"ok": true})
}

var currentValue = regexp.MustCompile(`^Current value for '[^']+' is '(.*)'(?: \(min: .*\))?\.$`)

func (s *server) readSetting(ctx context.Context, name, want string) (string, bool, error) {
	out, err := s.game.rcon(ctx, "setting "+name)
	if err != nil {
		return "", false, err
	}
	for _, l := range out {
		if m := currentValue.FindStringSubmatch(l); m != nil {
			return m[1], m[1] == want, nil
		}
	}
	return "", false, nil
}

// applyManaged restores the settings stored in the database after every (re)connect.
func (s *server) applyManaged(ctx context.Context) {
	man, err := s.db.managed()
	if err != nil {
		log.Printf("stored settings: %v", err)
		return
	}
	if len(man) == 0 {
		return
	}
	time.Sleep(2 * time.Second)
	cur, err := s.currentSettings(ctx)
	if err != nil {
		log.Printf("stored settings: %v", err)
		return
	}
	n := 0
	for name, want := range man {
		m, ok := s.meta[name]
		if !ok || !m.check(want) || cur[name] == want {
			continue
		}
		out, err := s.game.rcon(ctx, "setting "+name+" "+quote(want))
		if err != nil {
			log.Printf("stored settings: %v", err)
			return
		}
		if t := strings.Join(out, " "); errorLine.MatchString(t) {
			log.Printf("stored setting %s: %s", name, t)
			continue
		}
		n++
	}
	if n > 0 {
		log.Printf("restored %d stored settings", n)
		s.game.rcon(ctx, "saveconfig")
	}
}
