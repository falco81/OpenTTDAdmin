package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

func (s *server) getAddons(w http.ResponseWriter, r *http.Request, _ *Admin) {
	a := &s.addons
	files, err := a.files(r.Context())
	if err != nil {
		modFail(w, err)
		return
	}
	libs := map[string]int{}
	shown := []*addonFile{}
	for _, f := range files {
		if strings.HasSuffix(f.Type, "lib") {
			libs[strings.TrimSuffix(f.Type, "lib")]++
		} else {
			shown = append(shown, f)
		}
	}
	found := []modUpdate{}
	if f := s.lastCheck(r.Context(), "mods"); f != nil {
		found = append(found, f.Addons...)
	}
	reply(w, map[string]any{"files": shown, "libs": libs, "next": a.next(), "found": found, "own": scriptName})
}

func (s *server) getAddonsRunning(w http.ResponseWriter, r *http.Request, _ *Admin) {
	v, err := s.addons.runs(r.Context())
	if err != nil {
		modFail(w, err)
		return
	}
	reply(w, v)
}

func (s *server) postAddons(w http.ResponseWriter, r *http.Request, a *Admin) {
	var in struct {
		Action  string
		Key     string
		Company int
		Script  *usedScript
		Next    nextScripts
		Setup   *heightOption
	}
	if !readJSON(w, r, &in) {
		return
	}
	d := &s.addons
	// A slow step goes on when the page is closed.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 170*time.Second)
	defer cancel()
	answer := map[string]any{"ok": true}
	var err error
	switch in.Action {
	case "next":
		if err = d.setNext(ctx, in.Next); err == nil {
			n := []string{}
			for _, x := range in.Next.AI {
				n = append(n, x.Name)
			}
			if in.Next.GS != nil {
				n = append(n, in.Next.GS.Name)
			}
			s.log(a, "addons_next", "%s", strings.Join(n, ", "))
		}
	case "start_ai":
		if in.Script == nil {
			err = codeError("bad_request")
			break
		}
		var id int
		if id, err = d.startAI(ctx, *in.Script); err == nil {
			answer["company"] = id
			s.log(a, "ai_start", "%s: %d", cleanText(in.Script.Name), id)
		}
	case "stop_ai":
		if err = d.stopAI(ctx, in.Company); err == nil {
			s.log(a, "ai_stop", "company %d", in.Company)
		}
	case "use_gs", "play", "delete":
		if s.mods.working() || !s.mods.begin() {
			err = codeError("mods_busy")
			break
		}
		func() {
			defer s.mods.end()
			switch in.Action {
			case "use_gs":
				name := noScript
				if in.Script != nil {
					name = in.Script.Name
				}
				if err = d.useScript(ctx, in.Script); err == nil {
					s.log(a, "gs_use", "%s", cleanText(name))
				}
			case "play":
				var f *addonFile
				if f, _, err = d.file(ctx, in.Key); err != nil {
					return
				}
				if !isMap(f.Type) {
					err = codeError("bad_request")
					return
				}
				if s.game.connected() {
					if _, err = s.saveBeforeLoad(ctx); err != nil {
						return
					}
				}
				if err = d.playMap(ctx, f, in.Setup); err == nil {
					s.log(a, "map_start", "%s", f.Name)
				}
			case "delete":
				var name string
				if name, err = d.remove(ctx, in.Key); err == nil {
					s.log(a, "addons_delete", "%s", name)
				}
			}
		}()
	default:
		err = codeError("bad_request")
	}
	if errors.Is(err, errOffline) {
		oops(w, err)
		return
	}
	if err != nil {
		modFail(w, err)
		return
	}
	s.hub.broadcast("mods", nil)
	reply(w, answer)
}

// uploadAddon takes a package with a script, a scenario or a picture with heights.
func (s *server) uploadAddon(w http.ResponseWriter, r *http.Request, a *Admin) {
	if !sameOrigin(r) {
		fail(w, http.StatusForbidden, "bad_origin")
		return
	}
	k, name := kindNamed(r.URL.Query().Get("type")), safeModName(filepath.Base(r.URL.Query().Get("name")))
	ends := []string{".tar"}
	if k != nil && isMap(k.name) {
		ends = append(ends, k.holds...)
	}
	if k == nil || k.name == "newgrf" || !endsWith(name, ends) || strings.HasPrefix(name, addonSlot) {
		fail(w, http.StatusBadRequest, "addon_file")
		return
	}
	http.NewResponseController(w).SetReadDeadline(time.Now().Add(30 * time.Minute))
	if !s.mods.begin() {
		fail(w, http.StatusConflict, "mods_busy")
		return
	}
	defer s.mods.end()
	if err := s.addons.store(r.Context(), k, name, http.MaxBytesReader(w, r.Body, modUpload)); err != nil {
		modFail(w, err)
		return
	}
	s.log(a, "addons_upload", "%s", name)
	s.hub.broadcast("mods", nil)
	reply(w, map[string]bool{"ok": true})
}

func (a *addonStore) store(ctx context.Context, k *addonKind, name string, body io.Reader) error {
	packed := strings.HasSuffix(strings.ToLower(name), ".tar")
	dir := a.dir(k)
	if !packed {
		dir = filepath.Join(a.srv.cfg.OpenTTDDir, filepath.FromSlash(k.dir))
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	to := filepath.Join(dir, name)
	if isFile(to) {
		return codeError("addon_there")
	}
	tmp, err := os.MkdirTemp("", "openttdadmin-up-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	p := filepath.Join(tmp, name)
	if err := writeFile(p, body); err != nil {
		return err
	}
	if packed {
		if err := checkTar(p, k.holds); err != nil {
			return err
		}
	}
	if isMap(k.name) {
		if _, _, err := a.srv.overview(ctx, tmp, k.name, p); err != nil {
			return codeError("not_a_map")
		}
	}
	if err := copyFile(p, to); err != nil {
		return err
	}
	os.Chmod(to, 0644)
	if packed && isMap(k.name) { // the game reads names only of files outside packages
		id, sum := handID(to)
		f := &addonFile{Type: k.name, ID: id, MD5: sum, Name: strings.TrimSuffix(name, filepath.Ext(name)), Path: to, Size: fileSize(to), Own: true, At: time.Now().UTC()}
		sortAddon(f)
		return a.save(append(a.records(), f))
	}
	if !isMap(k.name) {
		r, err := a.scan(ctx)
		if err == nil && !slices.ContainsFunc(append(slices.Clone(r.AI), r.GS...), func(s *scriptInfo) bool { return s.Path == to }) {
			err = codeError("not_a_script")
		}
		if err != nil {
			os.Remove(to)
			return err
		}
		a.rescan(ctx, k.name)
	}
	return nil
}

// addonRows shows a part of the catalogue with what is already on the server.
func (s *server) getAddonCatalogue(w http.ResponseWriter, r *http.Request, kind string, cq *catalogueQuery) {
	q := r.URL.Query()
	l, err := s.addons.list(r.Context(), kind, q.Get("again") == "1")
	if err != nil {
		modFail(w, err)
		return
	}
	files := s.addons.records()
	items, kinds, regions := cq.pick(l.items)
	from, _ := strconv.Atoi(q.Get("from"))
	from = max(0, min(from, len(items)))
	type row struct {
		*catalogueItem
		State   string   `json:"state"`
		Picture string   `json:"picture"`
		Auto    bool     `json:"auto"`
		Map     *mapInfo `json:"map,omitempty"`
	}
	rows := []row{}
	for _, c := range items[from:min(len(items), from+24)] {
		x := row{catalogueItem: c, Auto: c.Size <= pictureAuto}
		if isMap(kind) {
			x.Picture, x.Map = s.pictures.state(c.key()), readMapInfo(c.key())
		}
		for _, f := range files {
			if f.key() == c.key() {
				x.State, x.Auto = "have", true
				break
			} else if f.Type == kind && f.ID == c.ID {
				x.State = "update"
			}
		}
		rows = append(rows, x)
	}
	reply(w, map[string]any{"total": len(items), "all": len(l.items), "kinds": kinds, "regions": regions, "items": rows, "listed": l.at, "version": l.version})
}
