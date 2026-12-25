package main

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

type modLoad struct {
	Name  string    `json:"name,omitempty"`
	Done  int       `json:"done"`
	Whole int       `json:"whole"`
	Error string    `json:"error,omitempty"`
	Text  string    `json:"detail,omitempty"`
	End   bool      `json:"end"`
	Time  time.Time `json:"time"`
}

func modFail(w http.ResponseWriter, err error) {
	var d detailError
	var c codeError
	var no refused
	switch {
	case errors.As(err, &d):
		failDetail(w, http.StatusConflict, d.code, d.detail)
	case errors.As(err, &c):
		fail(w, http.StatusConflict, string(c))
	case errors.As(err, &no):
		failDetail(w, http.StatusConflict, "refused", string(no))
	default:
		oops(w, err)
	}
}

func (s *server) getMods(w http.ResponseWriter, r *http.Request, _ *Admin) {
	m := &s.mods
	files, err := m.scan(r.Context())
	if err != nil {
		modFail(w, err)
		return
	}
	next, _, err := m.wanted()
	if err != nil {
		oops(w, err)
		return
	}
	for i := range next {
		if j := slices.IndexFunc(files, func(f *modFile) bool { return f.key() == next[i].key() }); j >= 0 {
			next[i].Name = files[j].Name
		} else {
			next[i].Missing = true
		}
	}
	g := s.game.snapshot().Game
	m.mu.Lock()
	defer m.mu.Unlock()
	type row struct {
		*modFile
		Official *bool  `json:"official"`
		Update   uint32 `json:"update,omitempty"` // number of a newer version in the catalogue
		Newer    string `json:"newer,omitempty"`
	}
	rows, have := []row{}, map[string]bool{}
	for _, f := range files {
		have[f.key()] = true
	}
	for _, f := range files {
		x := row{modFile: f}
		if v, ok := m.official[f.key()]; ok {
			x.Official = &v
		}
		for _, c := range m.catalogue {
			if c.ID == f.ID && !have[c.key()] {
				x.Update, x.Newer = c.Content, c.Version
			}
		}
		rows = append(rows, x)
	}
	reply(w, map[string]any{"files": rows, "next": next, "job": m.job, "load": m.load, "busy": m.busy, "listed": m.listed,
		"sameVersion": g.Version == clientVersion, "clientVersion": clientVersion})
	if m.official == nil && !m.asking && len(files) > 0 {
		m.asking = true
		go m.askOfficial(files)
	}
}

// askOfficial finds out which files players can download in the game.
func (m *mods) askOfficial(files []*modFile) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	known, err := knownContent(ctx, files)
	m.mu.Lock()
	m.asking = false
	if err != nil {
		log.Printf("mods: the catalogue does not answer: %v", err)
		m.official = map[string]bool{}
	} else {
		m.official = map[string]bool{}
		for _, f := range files {
			m.official[f.key()] = known[f.key()]
		}
	}
	m.mu.Unlock()
	if err == nil {
		m.srv.hub.broadcast("mods", nil)
	}
}

// changing refuses a request that would load another game in the middle of a change.
func (m *mods) changing(w http.ResponseWriter) bool {
	m.mu.Lock()
	on := m.busy && m.job != nil && m.job.State != "done" && m.job.State != "failed"
	m.mu.Unlock()
	if on {
		fail(w, http.StatusConflict, "mods_busy")
	}
	return on
}

func (s *server) getRunningMods(w http.ResponseWriter, r *http.Request, _ *Admin) {
	m := &s.mods
	m.mu.Lock()
	busy := m.busy
	m.mu.Unlock()
	if busy {
		fail(w, http.StatusConflict, "mods_busy")
		return
	}
	v, err := m.current(r.Context())
	if err != nil {
		modFail(w, err)
		return
	}
	reply(w, map[string]any{"mods": v.Mods, "uses": v.Uses})
}

// list returns the catalogue, at most an hour old.
func (m *mods) list(ctx context.Context, again bool) ([]*catalogueItem, error) {
	m.listing.Lock()
	defer m.listing.Unlock()
	m.mu.Lock()
	have, at := m.catalogue, m.listed
	m.mu.Unlock()
	if len(have) > 0 && time.Since(at) < time.Hour && !again {
		return have, nil
	}
	v := m.srv.game.snapshot().Game.Version
	if !gameVersionForm.MatchString(v) {
		v = clientVersion
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	list, err := listContent(ctx, v)
	if err != nil {
		if len(have) > 0 && !again {
			return have, nil
		}
		return nil, detailError{"mods_catalogue", err.Error()}
	}
	slices.SortStableFunc(list, func(a, b *catalogueItem) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	m.mu.Lock()
	m.catalogue, m.listed = list, time.Now().UTC()
	m.mu.Unlock()
	return list, nil
}

func (s *server) getModCatalogue(w http.ResponseWriter, r *http.Request, _ *Admin) {
	q := r.URL.Query()
	list, err := s.mods.list(r.Context(), q.Get("again") == "1")
	if err != nil {
		modFail(w, err)
		return
	}
	files, err := s.mods.scan(r.Context())
	if err != nil {
		modFail(w, err)
		return
	}
	words := strings.Fields(strings.ToLower(q.Get("q")))
	type row struct {
		*catalogueItem
		State string `json:"state"`
	}
	found := []row{}
	for _, c := range list {
		text := strings.ToLower(c.Name + " " + c.Text + " " + strings.Join(c.Tags, " "))
		if slices.ContainsFunc(words, func(x string) bool { return !strings.Contains(text, x) }) {
			continue
		}
		x := row{c, ""}
		for _, f := range files {
			if f.ID == c.ID {
				if f.MD5 == c.MD5 {
					x.State = "have"
					break
				}
				x.State = "update"
			}
		}
		found = append(found, x)
	}
	if len(words) > 0 { // names first
		rank := func(x row) int {
			n := strings.ToLower(x.Name)
			if slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(n, w) }) {
				return 1
			}
			return 0
		}
		slices.SortStableFunc(found, func(a, b row) int { return rank(a) - rank(b) })
	}
	from, _ := strconv.Atoi(q.Get("from"))
	from = max(0, min(from, len(found)))
	reply(w, map[string]any{"total": len(found), "all": len(list), "items": found[from:min(len(found), from+30)]})
}

// download gets items of the catalogue with everything they need.
func (m *mods) download(ids []uint32) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	state := func(change func(*modLoad)) {
		m.mu.Lock()
		l := *m.load
		change(&l)
		m.load = &l
		m.mu.Unlock()
		m.srv.hub.broadcast("mods", nil)
	}
	err := func() error {
		dir := m.dirs()[1]
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
		files, err := m.scan(ctx)
		if err != nil {
			return err
		}
		seen, todo := map[uint32]bool{}, []*catalogueItem{}
		for next := ids; len(next) > 0; {
			items, err := contentInfo(ctx, next)
			if err != nil {
				return err
			}
			if len(items) == 0 {
				return codeError("mod_gone")
			}
			next = nil
			for _, i := range items {
				if seen[i.Content] {
					continue
				}
				seen[i.Content] = true
				if i.kind == contentNewGRF && !slices.ContainsFunc(files, func(f *modFile) bool { return f.key() == i.key() }) {
					todo = append(todo, i)
				}
				for _, n := range i.Needs {
					if !seen[n] {
						next = append(next, n)
					}
				}
			}
			if len(seen) > 200 {
				return codeError("mod_big")
			}
		}
		for n, i := range todo {
			state(func(l *modLoad) { l.Name, l.Done, l.Whole = i.Name, n, len(todo) })
			if _, err := fetchContent(ctx, i, dir); err != nil {
				return err
			}
		}
		state(func(l *modLoad) { l.Done, l.Whole = len(todo), len(todo) })
		_, err = m.scan(ctx)
		return err
	}()
	if err != nil {
		log.Printf("mods: download: %v", err)
	}
	m.mu.Lock()
	m.busy, m.official = false, nil
	m.mu.Unlock()
	state(func(l *modLoad) {
		l.End, l.Time = true, time.Now().UTC()
		var c codeError
		if errors.As(err, &c) {
			l.Error = string(c)
		} else if err != nil {
			l.Error, l.Text = "mods_catalogue", err.Error()
		}
	})
}

func (s *server) postMods(w http.ResponseWriter, r *http.Request, a *Admin) {
	var in struct {
		Action string
		Mods   []gameMod
		IDs    []uint32
		Key    string
	}
	if !sameOrigin(r) {
		fail(w, http.StatusForbidden, "bad_origin")
		return
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "bad_request")
		return
	}
	m := &s.mods
	switch in.Action {
	case "next":
		list, err := m.known(r.Context(), in.Mods)
		if err != nil {
			modFail(w, err)
			return
		}
		res, err := m.try(r.Context(), list)
		if err != nil {
			modFail(w, err)
			return
		}
		b, _ := json.Marshal(list)
		if err := s.db.setOption(modsOption, string(b)); err != nil {
			oops(w, err)
			return
		}
		s.log(a, "mods_next", "%s", modNames(list))
		reply(w, map[string]any{"ok": true, "result": res.Mods})
	case "change":
		g := s.game.snapshot().Game
		if !g.Connected {
			fail(w, http.StatusServiceUnavailable, "offline")
			return
		}
		if g.Version != clientVersion {
			failDetail(w, http.StatusConflict, "mods_version", clientVersion)
			return
		}
		list, err := m.known(r.Context(), in.Mods)
		if err != nil {
			modFail(w, err)
			return
		}
		if !m.begin() {
			fail(w, http.StatusConflict, "mods_busy")
			return
		}
		unlock, ok := lockGame(s.cfg) // against an upgrade or a restore of the game
		if !ok {
			m.end()
			fail(w, http.StatusConflict, "mods_busy")
			return
		}
		s.log(a, "mods_change", "%s", modNames(list))
		m.step("save")
		go func() {
			defer unlock()
			m.change(context.Background(), list)
		}()
		reply(w, map[string]bool{"ok": true})
	case "download":
		if len(in.IDs) == 0 || len(in.IDs) > 100 {
			fail(w, http.StatusBadRequest, "bad_request")
			return
		}
		if !m.begin() {
			fail(w, http.StatusConflict, "mods_busy")
			return
		}
		m.mu.Lock()
		m.load = &modLoad{Whole: len(in.IDs)}
		m.mu.Unlock()
		s.log(a, "mods_download", "%d", len(in.IDs))
		go m.download(in.IDs)
		reply(w, map[string]bool{"ok": true})
	case "delete":
		if err := m.delete(r.Context(), in.Key); err != nil {
			modFail(w, err)
			return
		}
		s.log(a, "mods_delete", "%s", in.Key)
		reply(w, map[string]bool{"ok": true})
	default:
		fail(w, http.StatusBadRequest, "bad_request")
	}
}

func modNames(list []gameMod) string {
	n := []string{}
	for _, m := range list {
		n = append(n, m.Name)
	}
	t := strconv.Itoa(len(list)) + ": " + strings.Join(n, ", ")
	if len(t) > 400 {
		t = strings.ToValidUTF8(t[:400], "") + "…"
	}
	return t
}

// delete removes a file unless a list needs something in it.
func (m *mods) delete(ctx context.Context, key string) error {
	if !m.begin() {
		return codeError("mods_busy")
	}
	defer m.end()
	files, err := m.scan(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(files, func(f *modFile) bool { return f.key() == key })
	if i < 0 || !files[i].Removable {
		return codeError("mods_not_removable")
	}
	next, _, err := m.wanted()
	if err != nil {
		return err
	}
	used := map[string]bool{}
	for _, x := range next {
		used[x.key()] = true
	}
	if m.srv.game.snapshot().Game.Connected {
		run, err := activeMods(ctx, m.srv.cfg.GameAddr)
		if err != nil {
			return err
		}
		for _, x := range run {
			used[x.key()] = true
		}
	}
	for _, f := range files {
		if f.Path == files[i].Path && used[f.key()] {
			return detailError{"mods_used", f.Name}
		}
	}
	if err := os.Remove(files[i].Path); err != nil {
		return err
	}
	m.srv.hub.broadcast("mods", nil)
	return nil
}

// uploadMod takes a .grf, a .tar or a .zip with mods inside.
func (s *server) uploadMod(w http.ResponseWriter, r *http.Request, a *Admin) {
	if !sameOrigin(r) {
		fail(w, http.StatusForbidden, "bad_origin")
		return
	}
	m := &s.mods
	name := safeModName(filepath.Base(r.URL.Query().Get("name")))
	if !m.begin() {
		fail(w, http.StatusConflict, "mods_busy")
		return
	}
	defer m.end()
	added, err := m.store(r.Context(), name, http.MaxBytesReader(w, r.Body, modUpload))
	if err != nil {
		modFail(w, err)
		return
	}
	s.log(a, "mods_upload", "%s", name)
	m.mu.Lock()
	m.official = nil
	m.mu.Unlock()
	s.hub.broadcast("mods", nil)
	reply(w, map[string]any{"ok": true, "added": added})
}

func (m *mods) store(ctx context.Context, name string, body io.Reader) (int, error) {
	dir := m.dirs()[0]
	if err := os.MkdirAll(dir, 0755); err != nil {
		return 0, err
	}
	before, err := m.scan(ctx)
	if err != nil {
		return 0, err
	}
	tmp, err := os.CreateTemp(dir, ".openttdadmin-*")
	if err != nil {
		return 0, err
	}
	defer os.Remove(tmp.Name())
	_, err = io.Copy(tmp, body)
	if e := tmp.Close(); err == nil {
		err = e
	}
	if err != nil {
		return 0, err
	}
	made := []string{}
	undo := func(err error) (int, error) {
		for _, p := range made {
			os.Remove(p)
		}
		return 0, err
	}
	put := func(from, name string) error {
		b := make([]byte, 16)
		f, err := os.Open(from)
		if err != nil {
			return err
		}
		n, _ := io.ReadFull(f, b)
		f.Close()
		if !isGRF(b[:n]) {
			return codeError("not_a_mod")
		}
		to := filepath.Join(dir, name)
		if _, err := os.Stat(to); err == nil {
			return detailError{"mods_exists", name}
		}
		os.Chmod(from, 0644)
		if err := os.Rename(from, to); err != nil {
			return err
		}
		made = append(made, to)
		return nil
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".grf":
		err = put(tmp.Name(), name)
	case ".tar":
		if err = checkTar(tmp.Name()); err == nil {
			to := filepath.Join(dir, name)
			if _, e := os.Stat(to); e == nil {
				return 0, detailError{"mods_exists", name}
			}
			os.Chmod(tmp.Name(), 0644)
			if err = os.Rename(tmp.Name(), to); err == nil {
				made = append(made, to)
			}
		}
	case ".zip":
		var z *zip.ReadCloser
		if z, err = zip.OpenReader(tmp.Name()); err != nil {
			return 0, codeError("not_a_mod")
		}
		defer z.Close()
		err = codeError("not_a_mod")
		total := int64(0)
		for _, f := range z.File {
			ext := strings.ToLower(filepath.Ext(f.Name))
			if f.FileInfo().IsDir() || ext != ".grf" {
				continue
			}
			if len(made) >= 100 {
				err = codeError("mod_big")
				break
			}
			var part *os.File
			var in io.ReadCloser
			if in, err = f.Open(); err != nil {
				break
			}
			if part, err = os.CreateTemp(dir, ".openttdadmin-*"); err != nil {
				in.Close()
				break
			}
			var n int64
			n, err = io.Copy(part, io.LimitReader(in, maxModDownload-total+1))
			in.Close()
			part.Close()
			if total += n; err == nil && total > maxModDownload {
				err = codeError("mod_big")
			}
			if err == nil {
				err = put(part.Name(), safeModName(filepath.Base(f.Name)))
			}
			os.Remove(part.Name())
			if err != nil {
				break
			}
		}
	default:
		err = codeError("not_a_mod")
	}
	if err != nil {
		return undo(err)
	}
	after, err := m.scan(ctx)
	if err != nil {
		return undo(err)
	}
	added := 0
	for _, f := range after {
		if !slices.ContainsFunc(before, func(b *modFile) bool { return b.key() == f.key() }) {
			added++
		}
	}
	if added == 0 {
		return undo(codeError("mods_same"))
	}
	return added, nil
}

// The live game in the browser needs the same files as every other player.

func (s *server) getClientMods(w http.ResponseWriter, r *http.Request, _ *Admin) {
	out := []map[string]any{}
	run, err := activeMods(r.Context(), s.cfg.GameAddr)
	if err != nil {
		modFail(w, err)
		return
	}
	if len(run) > 0 {
		files, err := s.mods.scan(r.Context())
		if err != nil {
			modFail(w, err)
			return
		}
		for _, x := range run {
			if i := slices.IndexFunc(files, func(f *modFile) bool { return f.key() == x.key() }); i >= 0 {
				out = append(out, map[string]any{"key": x.key(), "size": files[i].Size})
			}
		}
	}
	reply(w, out)
}

func (s *server) getClientMod(w http.ResponseWriter, r *http.Request, _ *Admin) {
	files, err := s.mods.scan(r.Context())
	if err != nil {
		modFail(w, err)
		return
	}
	i := slices.IndexFunc(files, func(f *modFile) bool { return f.key() == r.URL.Query().Get("key") })
	if i < 0 {
		fail(w, http.StatusNotFound, "mods_missing")
		return
	}
	f, err := files[i].content()
	if err != nil {
		oops(w, err)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(files[i].Size, 10))
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable") // the key has the checksum
	io.Copy(w, f)
}
