package main

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
)

type server struct {
	cfg   *Config
	db    *store
	game  *Game
	hub   *Hub
	limit *throttle
	maps  mapper
	meta  map[string]settingMeta

	updates      updates
	gameUpdates  updates
	clientBuilds updates
	installed    installedGame
	open         openCompanies
	status       status
	backups      backups
	messages     messages
	rules        rules
	history      history
	roles        roles
	badges       badges
	powers       powers
	mods         mods
	addons       addonStore
	pictures     pictures
	geo          geo
	quit         func() // ends the service, systemd starts it again
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

// fail sends an error code that the web interface translates.
func fail(w http.ResponseWriter, status int, code string) { failDetail(w, status, code, "") }

func failDetail(w http.ResponseWriter, status int, code, detail string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": code, "detail": detail})
}

func oops(w http.ResponseWriter, err error) {
	if errors.Is(err, errOffline) {
		fail(w, http.StatusServiceUnavailable, "offline")
		return
	}
	log.Printf("request failed: %v", err)
	failDetail(w, http.StatusInternalServerError, "internal", err.Error())
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if !sameOrigin(r) {
		fail(w, http.StatusForbidden, "bad_origin")
		return false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(v); err != nil {
		fail(w, http.StatusBadRequest, "bad_request")
		return false
	}
	return true
}

func (s *server) routes() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("POST /api/login", s.login)
	m.HandleFunc("POST /api/logout", s.logout)
	m.HandleFunc("GET /api/me", s.auth(s.me))
	m.HandleFunc("GET /ws/events", s.auth(s.events))
	m.HandleFunc("GET /ws/game", s.auth(s.gameTunnel))
	m.HandleFunc("GET /api/chat", s.auth(s.getChat))
	m.HandleFunc("POST /api/chat", s.auth(s.postChat))
	m.HandleFunc("GET /api/status", s.auth(s.getStatus))
	m.HandleFunc("GET /api/status/export", s.auth(s.getStatusExport))
	m.HandleFunc("GET /api/status/history", s.auth(s.getStatusHistory))
	m.HandleFunc("GET /api/history", s.auth(s.getHistory))
	m.HandleFunc("GET /api/audit", s.auth(s.getAudit))
	m.HandleFunc("GET /api/log", s.auth(s.getLog))
	m.HandleFunc("GET /api/service", s.auth(s.getService))
	m.HandleFunc("POST /api/service", s.auth(s.postService))
	m.HandleFunc("POST /api/console", s.auth(s.postConsole))
	m.HandleFunc("POST /api/action", s.auth(s.postAction))
	m.HandleFunc("GET /api/bans", s.auth(s.getBans))
	m.HandleFunc("GET /api/settings", s.auth(s.getSettings))
	m.HandleFunc("POST /api/settings", s.auth(s.postSetting))
	m.HandleFunc("GET /api/secret", s.auth(s.getSecret))
	m.HandleFunc("POST /api/secret", s.auth(s.postSecret))
	m.HandleFunc("GET /api/saves", s.auth(s.getSaves))
	m.HandleFunc("POST /api/saves", s.auth(s.postSave))
	m.HandleFunc("GET /api/saves/file", s.auth(s.downloadSave))
	m.HandleFunc("PUT /api/saves/file", s.auth(s.uploadSave))
	m.HandleFunc("GET /api/map", s.auth(s.getMap))
	m.HandleFunc("POST /api/map", s.auth(s.postMap))
	m.HandleFunc("GET /api/map/{id}/info", s.auth(s.getMapInfo))
	m.HandleFunc("GET /api/map/{id}/tile", s.auth(s.getMapTile))
	m.HandleFunc("GET /api/map/{id}/{z}/{x}/{y}", s.auth(s.getMapPicture))
	m.HandleFunc("GET /api/access", s.auth(s.getAccess))
	m.HandleFunc("POST /api/access", s.auth(s.postAccess))
	m.HandleFunc("GET /api/company", s.auth(s.getCompany))
	m.HandleFunc("POST /api/company", s.auth(s.postCompany))
	m.HandleFunc("POST /api/company/password", s.auth(s.postCompanyPassword))
	m.HandleFunc("POST /api/company/open", s.auth(s.postCompanyOpen))
	m.HandleFunc("POST /api/company/editing", s.auth(s.postEditing))
	m.HandleFunc("GET /api/world", s.auth(s.getWorld))
	m.HandleFunc("POST /api/world", s.auth(s.postWorld))
	m.HandleFunc("GET /api/vehicles", s.auth(s.getVehicles))
	m.HandleFunc("POST /api/vehicles", s.auth(s.postVehicle))
	m.HandleFunc("GET /api/admins", s.auth(s.getAdmins))
	m.HandleFunc("POST /api/admins", s.auth(s.postAdmin))
	m.HandleFunc("POST /api/profile", s.auth(s.postProfile))
	m.HandleFunc("GET /api/update", s.auth(s.getUpdate))
	m.HandleFunc("POST /api/update", s.auth(s.postUpdate))
	m.HandleFunc("POST /api/countries", s.auth(s.postCountries))

	m.HandleFunc("GET /api/addons", s.auth(s.getAddons))
	m.HandleFunc("POST /api/addons", s.auth(s.postAddons))
	m.HandleFunc("GET /api/addons/running", s.auth(s.getAddonsRunning))
	m.HandleFunc("PUT /api/addons/file", s.auth(s.uploadAddon))
	m.HandleFunc("GET /api/mods", s.auth(s.getMods))
	m.HandleFunc("POST /api/mods", s.auth(s.postMods))
	m.HandleFunc("GET /api/mods/running", s.auth(s.getRunningMods))
	m.HandleFunc("GET /api/mods/catalogue", s.auth(s.getModCatalogue))
	m.HandleFunc("PUT /api/mods/file", s.auth(s.uploadMod))
	m.HandleFunc("GET /api/mods/picture", s.auth(s.getModPicture))
	m.HandleFunc("GET /api/mods/readme", s.auth(s.getReadme))
	m.HandleFunc("GET /api/mods/pictures", s.auth(s.getModPictures))
	m.HandleFunc("POST /api/mods/pictures", s.auth(s.postModPictures))
	m.HandleFunc("GET /api/mods/compat", s.auth(s.getModCompat))
	m.HandleFunc("GET /api/mods/client", s.auth(s.getClientMods))
	m.HandleFunc("GET /api/mods/client/file", s.auth(s.getClientMod))
	m.HandleFunc("GET /api/messages", s.auth(s.getMessages))
	m.HandleFunc("POST /api/messages", s.auth(s.postMessages))
	m.HandleFunc("GET /api/players", s.auth(s.getHistoryPlayers))
	m.HandleFunc("GET /api/players/one", s.auth(s.getHistoryPlayer))
	m.HandleFunc("GET /api/players/search", s.auth(s.getHistorySearch))
	m.HandleFunc("GET /api/players/record", s.auth(s.getHistoryRecord))
	m.HandleFunc("GET /api/players/around", s.auth(s.getHistoryAround))
	m.HandleFunc("GET /api/players/file", s.auth(s.getHistoryFile))
	m.HandleFunc("POST /api/players", s.auth(s.postHistory))
	m.HandleFunc("POST /api/players/role", s.auth(s.postRole))
	m.HandleFunc("POST /api/players/tag", s.auth(s.postBadges))
	m.HandleFunc("POST /api/players/powers", s.auth(s.postPowers))
	m.HandleFunc("POST /api/roles", s.auth(s.postRoleDef))
	m.HandleFunc("GET /api/rules", s.auth(s.getRules))
	m.HandleFunc("POST /api/rules", s.auth(s.postRules))
	m.HandleFunc("GET /api/backups", s.auth(s.getBackups))
	m.HandleFunc("POST /api/backups", s.auth(s.postBackups))
	m.HandleFunc("POST /api/backups/upload", s.auth(s.uploadBackup))
	m.HandleFunc("GET /api/backups/file", s.auth(s.downloadBackup))

	files := http.FileServer(http.Dir(s.cfg.WebDir))
	m.Handle("GET /game/", s.auth(func(w http.ResponseWriter, r *http.Request, _ *Admin) {
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline' 'wasm-unsafe-eval'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; connect-src 'self'; worker-src 'self' blob:; frame-ancestors 'self'; base-uri 'none'")
		// The large client files are stored compressed only.
		name, c := path.Base(r.URL.Path), s.client()
		// Another version may come from an older build, so the time alone does not say that a file is the same.
		w.Header().Set("ETag", fmt.Sprintf(`"%s-%d-%s"`, c.Version, c.Time.Unix(), version))
		if c.Built && (r.URL.Path == "/game/" || r.URL.Path == "/game/index.html") {
			if b, err := os.ReadFile(filepath.Join(c.game, "index.html")); err == nil {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b))
				return
			}
		}
		if f, err := os.Open(filepath.Join(c.game, name+".gz")); err == nil && r.URL.Path == "/game/"+name {
			defer f.Close()
			if fi, err := f.Stat(); err == nil {
				w.Header().Set("Content-Encoding", "gzip")
				w.Header().Set("Content-Type", map[string]string{".js": "text/javascript", ".wasm": "application/wasm"}[path.Ext(name)])
				if path.Ext(name) == ".data" {
					w.Header().Set("Content-Type", "application/octet-stream")
				}
				http.ServeContent(w, r, "", fi.ModTime(), f)
				return
			}
		}
		files.ServeHTTP(w, r)
	}))
	m.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		if strings.HasPrefix(r.URL.Path, "/flags/") {
			w.Header().Set("Cache-Control", "public, max-age=604800")
		}
		files.ServeHTTP(w, r)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; connect-src 'self'; frame-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		m.ServeHTTP(w, r)
	})
}

func (s *server) me(w http.ResponseWriter, r *http.Request, a *Admin) {
	reply(w, map[string]any{"name": a.Name, "lang": a.Lang, "version": version})
}

func (s *server) log(a *Admin, action, format string, v ...any) {
	if err := s.db.addAudit(a.Name, action, fmt.Sprintf(format, v...)); err != nil {
		log.Printf("audit: %v", err)
	}
}

// gameTunnel carries the network traffic of the browser game client.
func (s *server) gameTunnel(w http.ResponseWriter, r *http.Request, a *Admin) {
	d := net.Dialer{Timeout: 5 * time.Second}
	up, err := d.DialContext(r.Context(), "tcp", s.cfg.GameAddr)
	if err != nil {
		fail(w, http.StatusBadGateway, "offline")
		return
	}
	defer up.Close()
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"binary"}, CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(1 << 20)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	ws := websocket.NetConn(ctx, c, websocket.MessageBinary)
	s.log(a, "live_game", "joined from %s", clientIP(r))
	done := make(chan struct{}, 2)
	go func() { io.Copy(up, ws); done <- struct{}{} }()
	go func() { io.Copy(ws, up); done <- struct{}{} }()
	check := time.NewTicker(30 * time.Second)
	defer check.Stop()
	for {
		select {
		case <-done:
			return
		case <-check.C:
			if s.current(r) == nil {
				return
			}
		}
	}
}

func (s *server) recordChat(m ChatMessage) {
	if m.client != 0 && s.chatCommand(m) {
		return
	}
	if m.Kind == "rename" && s.rules.names.byServer(m.client, m.Text) {
		m.Kind = "renamed"
	}
	s.history.line(&m)
	if err := s.db.addChat(&m); err != nil {
		log.Printf("chat history: %v", err)
	}
	s.hub.broadcast("chat", m)
	s.messages.chat(m)
	s.rules.chat(m)
	if m.Kind == "rename" {
		for _, c := range s.game.snapshot().Clients {
			if c.ID == m.client {
				s.rules.nameSeen(c, m.Text, false)
			}
		}
	}
}

func (s *server) getChat(w http.ResponseWriter, r *http.Request, _ *Admin) {
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	v, err := s.db.chat(before, 100)
	if err != nil {
		oops(w, err)
		return
	}
	reply(w, v)
}

func (s *server) postChat(w http.ResponseWriter, r *http.Request, a *Admin) {
	var in struct {
		Target string
		ID     int
		Text   string
	}
	if !readJSON(w, r, &in) {
		return
	}
	in.Text = cleanText(in.Text)
	if in.Text == "" || len(in.Text) > 800 {
		fail(w, http.StatusBadRequest, "bad_text")
		return
	}
	m := ChatMessage{Kind: "admin", Author: a.Name, Text: in.Text}
	switch in.Target {
	case "company":
		if in.ID < 1 || in.ID > 15 {
			fail(w, http.StatusBadRequest, "bad_request")
			return
		}
		m.Kind, m.Company = "admin_company", in.ID
	case "client":
		m.Kind = "admin_private"
		for _, c := range s.game.snapshot().Clients {
			if int(c.ID) == in.ID {
				m.Author, m.visit = a.Name+" → "+c.Name, s.history.visitOf(c)
			}
		}
	}
	if err := s.game.say(a.Name, in.Target, in.ID, in.Text); err != nil {
		oops(w, err)
		return
	}
	s.recordChat(m)
	reply(w, map[string]bool{"ok": true})
}

func (s *server) getHistory(w http.ResponseWriter, r *http.Request, _ *Admin) {
	h, _ := strconv.Atoi(r.URL.Query().Get("hours"))
	if h < 1 || h > 24*90 {
		h = 24
	}
	v, err := s.db.history(h)
	if err != nil {
		oops(w, err)
		return
	}
	reply(w, v)
}

func (s *server) getAudit(w http.ResponseWriter, r *http.Request, _ *Admin) {
	v, err := s.db.audit(300)
	if err != nil {
		oops(w, err)
		return
	}
	reply(w, v)
}

func (s *server) getLog(w http.ResponseWriter, r *http.Request, _ *Admin) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, "journalctl", "-u", s.cfg.Service, "-n", "1500", "--no-pager", "-o", "short-iso").Output()
	if err != nil {
		oops(w, fmt.Errorf("journalctl: %w", err))
		return
	}
	b = ownQuestions.ReplaceAll(b, nil)
	// Console commands are logged by the game; never show passwords passed that way.
	if l := bytes.SplitAfter(b, []byte("\n")); len(l) > 301 {
		b = bytes.Join(l[len(l)-301:], nil)
	}
	reply(w, map[string]string{"text": chatPassword.ReplaceAllString(secretArg.ReplaceAllString(string(b), "${1}…"), "${1} …")})
}

// ownQuestions are the lines the page Status causes, see askGame.
var ownQuestions = regexp.MustCompile(`(?m)^.*Rcon command from 'OpenTTDAdmin'[^\n]*: fps\r?(?:\n|\z)`)

var chatPassword = regexp.MustCompile(`(?i)(!(?:join|password)) [^\n]+`)

var secretArg = regexp.MustCompile(`(?i)((?:password|_pw|secret|\bpass)\w*["' =:]+)[^\n]+`)

func (s *server) getService(w http.ResponseWriter, r *http.Request, _ *Admin) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, "systemctl", "show", s.cfg.Service, "--timestamp=unix",
		"-p", "ActiveState,SubState,ActiveEnterTimestamp,MemoryCurrent,CPUUsageNSec").Output()
	if err != nil {
		oops(w, fmt.Errorf("systemctl: %w", err))
		return
	}
	out := map[string]string{}
	for _, l := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(l, "="); ok {
			out[k] = strings.TrimPrefix(v, "@")
		}
	}
	reply(w, out)
}

func (s *server) postService(w http.ResponseWriter, r *http.Request, a *Admin) {
	var in struct{ Action string }
	if !readJSON(w, r, &in) {
		return
	}
	if in.Action != "start" && in.Action != "stop" && in.Action != "restart" {
		fail(w, http.StatusBadRequest, "bad_request")
		return
	}
	if in.Action != "start" && s.mods.changing(w) {
		return
	}
	s.log(a, "service", "%s", in.Action)
	if in.Action != "start" {
		s.messages.beforeStop(r.Context())
	}
	// The game saves itself while stopping, which can take a while on large maps.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 150*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, "systemctl", "--no-ask-password", in.Action, s.cfg.Service).CombinedOutput()
	if err != nil {
		failDetail(w, http.StatusInternalServerError, "service_failed", strings.TrimSpace(string(b)))
		return
	}
	reply(w, map[string]bool{"ok": true})
}

func (s *server) postConsole(w http.ResponseWriter, r *http.Request, a *Admin) {
	var in struct{ Command string }
	if !readJSON(w, r, &in) {
		return
	}
	in.Command = strings.TrimSpace(strings.Map(func(c rune) rune {
		if c < 32 {
			return ' '
		}
		return c
	}, in.Command))
	if in.Command == "" {
		fail(w, http.StatusBadRequest, "bad_request")
		return
	}
	s.log(a, "console", "%s", secretArg.ReplaceAllString(in.Command, "${1}…"))
	out, err := s.game.rcon(r.Context(), in.Command)
	if err != nil {
		oops(w, err)
		return
	}
	reply(w, map[string]any{"lines": out})
}

var errorLine = regexp.MustCompile(`(?i)not a valid|does not exist|invalid|cannot|unable|unknown|failed|not found|must be|must enter|no company|not available|only available|already`)

func (s *server) postAction(w http.ResponseWriter, r *http.Request, a *Admin) {
	var in struct {
		Action  string
		Client  uint32
		Company int
		Text    string
		Value   string
	}
	if !readJSON(w, r, &in) {
		return
	}
	reason := ""
	if t := cleanText(in.Text); t != "" {
		if len(t) > 200 {
			fail(w, http.StatusBadRequest, "bad_text")
			return
		}
		reason = " " + quote(t)
	}
	validCompany := in.Company >= 1 && in.Company <= 15
	cmd := ""
	switch in.Action {
	case "kick":
		cmd = fmt.Sprintf("kick %d%s", in.Client, reason)
	case "ban":
		for _, c := range s.game.snapshot().Clients {
			if c.ID == in.Client && c.Web {
				// All browser clients share the loopback address.
				fail(w, http.StatusBadRequest, "ban_web")
				return
			}
		}
		cmd = fmt.Sprintf("ban %d%s", in.Client, reason)
	case "ban_address": // somebody who is not here now
		ip, err := netip.ParseAddr(in.Value)
		if err != nil || ip.IsLoopback() || ip.Zone() != "" {
			fail(w, http.StatusBadRequest, "ban_address")
			return
		}
		cmd = "ban " + ip.String() + reason
	case "unban":
		if _, err := strconv.Atoi(in.Value); err != nil {
			fail(w, http.StatusBadRequest, "bad_request")
			return
		}
		cmd = "unban " + in.Value
		if ip := s.bannedAddress(r.Context(), in.Value); ip != "" {
			// An automatic ban of this address ends as a whole, with its key.
			cmd = "unban " + ip
			defer s.rules.lift(context.WithoutCancel(r.Context()), func(b *autoBan) bool { return b.Address && b.IP == ip })
		}
	case "move":
		if !validCompany && in.Company != spectator {
			fail(w, http.StatusBadRequest, "bad_request")
			return
		}
		cmd = fmt.Sprintf("move %d %d", in.Client, in.Company)
	case "allow":
		if !validCompany {
			fail(w, http.StatusBadRequest, "bad_request")
			return
		}
		cmd = fmt.Sprintf("authorized_key add company:%d client:%d", in.Company, in.Client)
	case "disallow_all":
		if !validCompany {
			fail(w, http.StatusBadRequest, "bad_request")
			return
		}
		cmd = fmt.Sprintf("authorized_key remove company:%d all", in.Company)
	case "reset_company":
		if !validCompany {
			fail(w, http.StatusBadRequest, "bad_request")
			return
		}
		cmd = fmt.Sprintf("reset_company %d", in.Company)
	case "rename":
		if t := cleanText(in.Text); t == "" || len(t) > 24 {
			fail(w, http.StatusBadRequest, "bad_text")
			return
		}
		cmd = fmt.Sprintf("client_name %d%s", in.Client, reason)
	case "pause", "unpause":
		cmd = in.Action
	case "newgame":
		cmd = "newgame"
		if in.Value != "" {
			n, err := strconv.ParseUint(in.Value, 10, 32)
			if err != nil {
				fail(w, http.StatusBadRequest, "bad_seed")
				return
			}
			cmd += " " + strconv.FormatUint(n, 10)
		}
	default:
		fail(w, http.StatusBadRequest, "bad_request")
		return
	}
	if in.Action == "disallow_all" {
		s.removeKeys(w, r, a, in.Company)
		return
	}
	s.log(a, in.Action, "%s", cmd)
	if in.Action == "newgame" {
		if s.mods.changing(w) {
			return
		}
		if err := s.mods.prepareNew(r.Context()); err != nil {
			modFail(w, err)
			return
		}
	}
	if in.Action == "pause" {
		s.messages.beforePause(r.Context())
	}
	out, err := s.game.rcon(r.Context(), cmd)
	if err != nil {
		if in.Action == "newgame" {
			reply(w, map[string]bool{"ok": true})
			return
		}
		oops(w, err)
		return
	}
	if t := strings.Join(out, "\n"); errorLine.MatchString(t) {
		failDetail(w, http.StatusConflict, "refused", t)
		return
	}
	if in.Action == "pause" || in.Action == "unpause" {
		s.game.setPaused(in.Action == "pause", true)
	}
	reply(w, map[string]any{"ok": true, "lines": out})
}

var hexKey = regexp.MustCompile(`\b[0-9A-Fa-f]{64}\b`)

func (s *server) removeKeys(w http.ResponseWriter, r *http.Request, a *Admin, company int) {
	n, err := s.dropKeys(r.Context(), company)
	if err != nil {
		oops(w, err)
		return
	}
	s.log(a, "disallow_all", "company %d, %d keys", company, n)
	reply(w, map[string]any{"ok": true, "removed": n})
}

// dropKeys removes everyone from a company. An open company is locked with it.
func (s *server) dropKeys(ctx context.Context, company int) (int, error) {
	all, err := s.companyKeys(ctx)
	if err != nil {
		return 0, err
	}
	if err := s.lockCompany(ctx, company); err != nil && !errors.Is(err, errNoCompany) {
		return 0, err
	}
	for _, k := range all[company] {
		if err := s.changeKey(ctx, company, k, false); err != nil {
			return 0, err
		}
	}
	return len(all[company]), nil
}

func (s *server) getBans(w http.ResponseWriter, r *http.Request, _ *Admin) {
	out, err := s.game.rcon(r.Context(), "banlist")
	if err != nil {
		oops(w, err)
		return
	}
	list := []map[string]string{}
	re := regexp.MustCompile(`^\s*(\d+)\)\s+(.+)$`)
	for _, l := range out {
		if m := re.FindStringSubmatch(l); m != nil {
			list = append(list, map[string]string{"index": m[1], "address": m[2]})
		}
	}
	reply(w, list)
}

// Saved games.

var saveName = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N} ._()-]{0,99}$`)

const (
	loadSlot   = "OpenTTDAdmin-load"
	beforeLoad = "before-load"
)

// completeSave reports whether a file is a finished OpenTTD saved game.
func completeSave(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 8)
	if _, err := io.ReadFull(f, head); err != nil {
		return false
	}
	switch string(head[:4]) {
	case "OTTX": // xz streams end with "YZ"
		tail := make([]byte, 2)
		if _, err := f.Seek(-2, io.SeekEnd); err != nil {
			return false
		}
		_, err := io.ReadFull(f, tail)
		return err == nil && string(tail) == "YZ"
	case "OTTZ":
		z, err := zlib.NewReader(f)
		if err != nil {
			return false
		}
		_, err = io.Copy(io.Discard, z)
		return err == nil
	case "OTTN", "OTTD":
		return true
	}
	return false
}

// waitComplete waits for a save that is still being written in the background.
func waitComplete(ctx context.Context, path string) error {
	last, end := int64(-1), time.Now().Add(60*time.Second)
	for time.Now().Before(end) {
		fi, err := os.Stat(path)
		if err == nil && fi.Size() == last && completeSave(path) {
			return nil
		}
		if err == nil {
			if fi.Size() == last && time.Since(fi.ModTime()) > 15*time.Second {
				break // not growing any more, so it is damaged
			}
			last = fi.Size()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(700 * time.Millisecond):
		}
	}
	return errors.New("incomplete save")
}

type saveInfo struct {
	Name  string    `json:"name"`
	Auto  bool      `json:"auto"`
	Size  int64     `json:"size"`
	Time  time.Time `json:"time"`
	Fixed bool      `json:"fixed"`
}

func (s *server) saveDir(auto bool) string {
	d := filepath.Join(s.cfg.OpenTTDDir, "save")
	if auto {
		d = filepath.Join(d, "autosave")
	}
	return d
}

func (s *server) savePath(name string, auto bool) (string, bool) {
	if !saveName.MatchString(name) || !strings.HasSuffix(strings.ToLower(name), ".sav") || strings.Contains(name, "..") {
		return "", false
	}
	return filepath.Join(s.saveDir(auto), name), true
}

func (s *server) getSaves(w http.ResponseWriter, r *http.Request, _ *Admin) {
	out := []saveInfo{}
	for _, auto := range []bool{false, true} {
		es, err := os.ReadDir(s.saveDir(auto))
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			oops(w, err)
			return
		}
		for _, e := range es {
			fi, err := e.Info()
			if err != nil || !fi.Mode().IsRegular() || !strings.HasSuffix(strings.ToLower(e.Name()), ".sav") || e.Name() == loadSlot+".sav" || e.Name() == mapSlot+".sav" || e.Name() == exportSlot+".sav" || e.Name() == modsSlot+".sav" {
				continue
			}
			out = append(out, saveInfo{Name: e.Name(), Auto: auto, Size: fi.Size(), Time: fi.ModTime().UTC()})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	reply(w, out)
}

func (s *server) postSave(w http.ResponseWriter, r *http.Request, a *Admin) {
	var in struct {
		Action string
		Name   string
		Auto   bool
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Action == "save" && !strings.HasSuffix(strings.ToLower(in.Name), ".sav") {
		in.Name += ".sav"
	}
	p, ok := s.savePath(in.Name, in.Auto && in.Action != "save")
	if !ok {
		fail(w, http.StatusBadRequest, "bad_name")
		return
	}
	switch in.Action {
	case "save":
		s.log(a, "save_game", "%s", in.Name)
		out, err := s.game.rcon(r.Context(), "save "+quote(strings.TrimSuffix(in.Name, ".sav")))
		if err != nil {
			oops(w, err)
			return
		}
		if t := strings.Join(out, "\n"); strings.Contains(t, "failed") {
			failDetail(w, http.StatusConflict, "refused", t)
			return
		}
	case "delete":
		if err := os.Remove(p); err != nil {
			fail(w, http.StatusNotFound, "no_such_save")
			return
		}
		s.log(a, "delete_save", "%s", in.Name)
	case "load":
		if s.mods.changing(w) {
			return
		}
		// A dedicated server silently starts a new random map when a file turns out
		// to be unreadable, so only complete files may ever reach it.
		if err := waitComplete(r.Context(), p); err != nil {
			fail(w, http.StatusConflict, "save_incomplete")
			return
		}
		if filepath.Clean(p) != filepath.Join(s.saveDir(false), beforeLoad+".sav") {
			if _, err := s.saveBeforeLoad(r.Context()); err != nil {
				loadFail(w, err)
				return
			}
		}
		// The game can only load from its current console directory, so the chosen
		// file is first copied to a fixed slot there.
		if err := copyFile(p, filepath.Join(s.saveDir(false), loadSlot+".sav")); err != nil {
			fail(w, http.StatusNotFound, "no_such_save")
			return
		}
		s.log(a, "load_game", "%s", in.Name)
		if err := s.loadFromSlot(r.Context()); err != nil {
			loadFail(w, err)
			return
		}
	default:
		fail(w, http.StatusBadRequest, "bad_request")
		return
	}
	reply(w, map[string]bool{"ok": true})
}

type refused string

func (e refused) Error() string { return string(e) }

var errBackup = errors.New("the running game could not be saved")

func loadFail(w http.ResponseWriter, err error) {
	var no refused
	switch {
	case errors.As(err, &no):
		failDetail(w, http.StatusConflict, "refused", string(no))
	case errors.Is(err, errBackup):
		fail(w, http.StatusConflict, "backup_failed")
	default:
		oops(w, err)
	}
}

// saveBeforeLoad keeps the running game in a fixed file, so that a load can be undone.
func (s *server) saveBeforeLoad(ctx context.Context) (string, error) {
	return s.saveAs(ctx, beforeLoad)
}

// saveAs saves the running game and waits until the file is complete.
func (s *server) saveAs(ctx context.Context, name string) (string, error) {
	p := filepath.Join(s.saveDir(false), name+".sav")
	before := time.Time{}
	if fi, err := os.Stat(p); err == nil {
		before = fi.ModTime()
	}
	out, err := s.game.rcon(ctx, "save "+quote(name))
	if err != nil {
		return "", err
	}
	if t := strings.Join(out, " "); strings.Contains(t, "failed") {
		return "", refused(t)
	}
	for i := 0; i < 50; i++ { // the file is written in the background
		if fi, err := os.Stat(p); err == nil && fi.ModTime().After(before) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err := waitComplete(ctx, p); err != nil {
		return "", errBackup
	}
	return p, nil
}

func (s *server) loadFromSlot(ctx context.Context) error {
	if _, err := s.game.rcon(ctx, "ls"); err != nil {
		return err
	}
	out, err := s.game.rcon(ctx, "load "+loadSlot+".sav")
	if t := strings.Join(out, "\n"); err == nil && errorLine.MatchString(t) {
		return refused(t)
	}
	return nil
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	return writeFile(to, in)
}

func writeFile(to string, in io.Reader) error {
	f, err := os.CreateTemp(filepath.Dir(to), ".openttdadmin-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := io.Copy(f, in); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), to)
}

func (s *server) downloadSave(w http.ResponseWriter, r *http.Request, a *Admin) {
	q := r.URL.Query()
	p, ok := s.savePath(q.Get("name"), q.Get("auto") == "1")
	if !ok {
		fail(w, http.StatusBadRequest, "bad_name")
		return
	}
	f, err := os.Open(p)
	if err != nil {
		fail(w, http.StatusNotFound, "no_such_save")
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		oops(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="save.sav"; filename*=UTF-8''`+strings.ReplaceAll(urlEscape(q.Get("name")), "+", "%20"))
	http.ServeContent(w, r, "", fi.ModTime(), f)
}

func (s *server) uploadSave(w http.ResponseWriter, r *http.Request, a *Admin) {
	name := r.URL.Query().Get("name")
	p, ok := s.savePath(name, false)
	if !ok {
		fail(w, http.StatusBadRequest, "bad_name")
		return
	}
	if _, err := os.Stat(p); err == nil {
		fail(w, http.StatusConflict, "save_exists")
		return
	}
	body := http.MaxBytesReader(w, r.Body, 256<<20)
	head := make([]byte, 4)
	if _, err := io.ReadFull(body, head); err != nil || !strings.HasPrefix(string(head), "OTT") {
		fail(w, http.StatusBadRequest, "not_a_save")
		return
	}
	if err := writeFile(p, io.MultiReader(strings.NewReader(string(head)), body)); err != nil {
		oops(w, err)
		return
	}
	if !completeSave(p) {
		os.Remove(p)
		fail(w, http.StatusBadRequest, "not_a_save")
		return
	}
	// A fresh upload must not become the newest file that the server starts from.
	old := time.Now().AddDate(-10, 0, 0)
	os.Chtimes(p, old, old)
	s.log(a, "upload_save", "%s", name)
	reply(w, map[string]bool{"ok": true})
}

// Administrators.

func (s *server) getAdmins(w http.ResponseWriter, r *http.Request, _ *Admin) {
	v, err := s.db.admins()
	if err != nil {
		oops(w, err)
		return
	}
	reply(w, v)
}

func (s *server) postAdmin(w http.ResponseWriter, r *http.Request, a *Admin) {
	var in struct {
		Action, Name, Password, Repeat string
		ID                             int64
	}
	if !readJSON(w, r, &in) {
		return
	}
	switch in.Action {
	case "create":
		if !adminName.MatchString(in.Name) {
			fail(w, http.StatusBadRequest, "bad_admin_name")
			return
		}
		if in.Password != in.Repeat {
			fail(w, http.StatusBadRequest, "passwords_differ")
			return
		}
		if err := validPassword(in.Password); err != nil {
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
		if _, err := s.db.db.Exec(`INSERT INTO admins (name,password,created) VALUES (?,?,?)`, in.Name, hashPassword(in.Password), time.Now().UTC()); err != nil {
			fail(w, http.StatusConflict, "admin_exists")
			return
		}
		s.log(a, "create_admin", "%s", in.Name)
	case "delete":
		if in.ID == a.ID {
			fail(w, http.StatusBadRequest, "delete_self")
			return
		}
		var name string
		s.db.db.QueryRow(`SELECT name FROM admins WHERE id=?`, in.ID).Scan(&name)
		if _, err := s.db.db.Exec(`DELETE FROM admins WHERE id=?`, in.ID); err != nil {
			oops(w, err)
			return
		}
		s.log(a, "delete_admin", "%s", name)
	default:
		fail(w, http.StatusBadRequest, "bad_request")
		return
	}
	reply(w, map[string]bool{"ok": true})
}

func (s *server) postProfile(w http.ResponseWriter, r *http.Request, a *Admin) {
	var in struct{ Lang, Old, New, Repeat string }
	if !readJSON(w, r, &in) {
		return
	}
	if in.Lang == "en" || in.Lang == "cs" {
		if _, err := s.db.db.Exec(`UPDATE admins SET lang=? WHERE id=?`, in.Lang, a.ID); err != nil {
			oops(w, err)
			return
		}
	}
	if in.New != "" {
		if in.New != in.Repeat {
			fail(w, http.StatusBadRequest, "passwords_differ")
			return
		}
		key := "pw:" + strconv.FormatInt(a.ID, 10)
		if s.limit.blocked(key) {
			fail(w, http.StatusTooManyRequests, "too_many_attempts")
			return
		}
		var hash string
		if err := s.db.db.QueryRow(`SELECT password FROM admins WHERE id=?`, a.ID).Scan(&hash); err != nil {
			oops(w, err)
			return
		}
		if !checkPassword(hash, in.Old) {
			s.limit.fail(key)
			fail(w, http.StatusBadRequest, "bad_old_password")
			return
		}
		if err := validPassword(in.New); err != nil {
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
		if _, err := s.db.db.Exec(`UPDATE admins SET password=? WHERE id=?`, hashPassword(in.New), a.ID); err != nil {
			oops(w, err)
			return
		}
		s.db.db.Exec(`DELETE FROM sessions WHERE admin_id=? AND token<>?`, a.ID, sessionToken(r))
		s.log(a, "change_password", "")
	}
	reply(w, map[string]bool{"ok": true})
}
