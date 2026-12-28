package main

import (
	"archive/tar"
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Add-ons other than mods: computer players (AI), game scripts, scenarios and height maps. They come from the same
// catalogue. A player needs none of them, only the server does.

const (
	addonFiles  = "addons_files" // what was downloaded or uploaded
	addonNext   = "addons_next"  // scripts of new maps
	addonMaps   = "addons_maps"  // how height maps are used
	addonSlot   = "OpenTTDAdmin-load"
	noScript    = "none"
	maxAIs      = 14
	maxInterval = 500 // minutes, limit of the game
)

// addonKind is one type of content in the catalogue.
type addonKind struct {
	name  string
	nr    int
	dir   string
	holds []string // ends of names, at least one such file must be in a package
}

var addonKinds = []addonKind{
	{"newgrf", contentNewGRF, "newgrf", []string{".grf"}},
	{"ai", 3, "ai", []string{"info.nut"}},
	{"ailib", 4, "ai/library", []string{"library.nut"}},
	{"scenario", 5, "scenario", []string{".scn", ".sv0", ".ss0"}},
	{"heightmap", 6, "scenario/heightmap", []string{".png", ".bmp"}},
	{"gs", 9, "game", []string{"info.nut"}},
	{"gslib", 10, "game/library", []string{"library.nut"}},
}

func kindNamed(name string) *addonKind {
	for i := range addonKinds {
		if addonKinds[i].name == name {
			return &addonKinds[i]
		}
	}
	return nil
}

func kindNumber(nr int) *addonKind {
	for i := range addonKinds {
		if addonKinds[i].nr == nr {
			return &addonKinds[i]
		}
	}
	return nil
}

func isMap(kind string) bool { return kind == "scenario" || kind == "heightmap" }

// addonFile is something on the server. Packages from the catalogue keep what the catalogue said about them.
type addonFile struct {
	Type    string        `json:"type"`
	ID      string        `json:"id"`
	MD5     string        `json:"md5"`
	Name    string        `json:"name"`
	Version string        `json:"version"`
	URL     string        `json:"url,omitempty"`
	Text    string        `json:"text"`
	Tags    []string      `json:"tags"`
	Regions []string      `json:"regions"`
	Kind    string        `json:"kind"`
	Does    []string      `json:"does,omitempty"`
	Size    int64         `json:"size"`
	Path    string        `json:"path"`
	Needs   []string      `json:"needs,omitempty"`
	At      time.Time     `json:"at"`
	Own     bool          `json:"own,omitempty"`    // not from the catalogue
	Script  *scriptInfo   `json:"script,omitempty"` // what the game says about it
	Old     bool          `json:"old,omitempty"`    // a newer version is here too
	Fixed   bool          `json:"fixed,omitempty"`  // part of OpenTTDAdmin
	Picture string        `json:"picture"`
	Map     *mapInfo      `json:"map,omitempty"`
	Setup   *heightOption `json:"setup,omitempty"`
}

func (f *addonFile) key() string { return f.ID + "|" + f.MD5 }

type scriptSetting struct {
	Name   string  `json:"name"`
	Text   string  `json:"text"`
	Min    int     `json:"min"`
	Max    int     `json:"max"`
	Def    int     `json:"def"`
	Step   int     `json:"step"`
	Bool   bool    `json:"bool"`
	Dev    bool    `json:"dev"`
	Values [][]any `json:"values"`
}

type scriptInfo struct {
	Name     string          `json:"name"`
	Short    string          `json:"short"`
	Number   int             `json:"number"`
	Author   string          `json:"author"`
	Text     string          `json:"text"`
	Date     string          `json:"date"`
	URL      string          `json:"url"`
	Path     string          `json:"path"`
	Settings []scriptSetting `json:"settings"`
}

// usedScript is a script with its settings in the way the game writes them: name=1,other=2.
type usedScript struct {
	Name     string `json:"name"`
	Number   int    `json:"number,omitempty"`
	Settings string `json:"settings"`
}

type runningScripts struct {
	AI map[string]*usedScript `json:"ai"` // by company
	GS *usedScript            `json:"gs"`
}

// nextScripts are scripts of new maps.
type nextScripts struct {
	AI       []usedScript `json:"ai"`
	Interval int          `json:"interval"` // minutes between two computer players, 0 starts all at once
	GS       *usedScript  `json:"gs"`
	Chosen   bool         `json:"chosen"` // somebody has changed it here
}

type addonStore struct {
	srv *server

	mu      sync.Mutex
	stamp   string
	scripts *modResult // of files with this stamp

	listing sync.Mutex
	lists   map[string]*addonList

	reading sync.Mutex
	running *runningScripts
	runKey  string
}

type addonList struct {
	items   []*catalogueItem
	at      time.Time
	version string
}

func (a *addonStore) dir(k *addonKind) string {
	return filepath.Join(a.srv.cfg.OpenTTDDir, "content_download", filepath.FromSlash(k.dir))
}

/* ---- what is on the server ---- */

func (a *addonStore) records() (out []*addonFile) {
	a.srv.db.jsonOption(addonFiles, &out)
	return slices.DeleteFunc(out, func(f *addonFile) bool { return f == nil || !isFile(f.Path) })
}

func (a *addonStore) save(list []*addonFile) error {
	keep := make([]addonFile, len(list))
	for i, f := range list {
		keep[i] = *f
		keep[i].Script, keep[i].Map, keep[i].Picture, keep[i].Old, keep[i].Setup = nil, nil, "", false, nil
	}
	return a.srv.db.setJSONOption(addonFiles, keep)
}

func (a *addonStore) scriptStamp() string {
	var b strings.Builder
	for _, d := range []string{"ai", "game", "content_download/ai", "content_download/game"} {
		filepath.WalkDir(filepath.Join(a.srv.cfg.OpenTTDDir, filepath.FromSlash(d)), func(p string, e fs.DirEntry, err error) error {
			if err == nil && !e.IsDir() && (strings.HasSuffix(p, ".nut") || strings.HasSuffix(p, ".tar")) {
				if i, err := os.Stat(p); err == nil {
					fmt.Fprintln(&b, p, i.Size(), i.ModTime().UnixNano())
				}
			}
			return nil
		})
	}
	return b.String()
}

// scan asks the separate copy of the game about scripts, again only after a change of files.
func (a *addonStore) scan(ctx context.Context) (*modResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.scriptStamp()
	if a.scripts != nil && a.stamp == now {
		return a.scripts, nil
	}
	r, err := a.srv.mods.tool(ctx, "scripts")
	if err != nil {
		return nil, err
	}
	a.scripts, a.stamp = r, now
	return r, nil
}

// handID gives a file that is not from the catalogue an ID that stays the same.
func handID(p string) (id, sum string) {
	h := md5.Sum([]byte(filepath.Base(p)))
	at := ""
	if i, err := os.Stat(p); err == nil {
		at = fmt.Sprint(i.Size(), i.ModTime().UnixNano())
	}
	m := md5.Sum([]byte(p + at))
	return strings.ToUpper(hex.EncodeToString(h[:4])), strings.ToUpper(hex.EncodeToString(m[:]))
}

func fileSize(p string) int64 {
	if i, err := os.Stat(p); err == nil {
		return i.Size()
	}
	return 0
}

// files lists everything on the server, libraries included.
func (a *addonStore) files(ctx context.Context) ([]*addonFile, error) {
	r, err := a.scan(ctx)
	if err != nil {
		return nil, err
	}
	out := a.records()
	for kind, list := range map[string][]*scriptInfo{"ai": r.AI, "gs": r.GS} {
		for _, s := range list {
			if i := slices.IndexFunc(out, func(f *addonFile) bool { return f.Type == kind && f.Path == s.Path }); i >= 0 {
				out[i].Script = s
				continue
			}
			f := &addonFile{Type: kind, Name: s.Name, Version: strconv.Itoa(s.Number), Text: s.Text, URL: s.URL, Path: s.Path, Own: true, Script: s}
			f.ID, f.MD5 = handID(s.Path)
			f.Size = fileSize(s.Path)
			f.Fixed = kind == "gs" && s.Name == scriptName
			if strings.HasSuffix(s.Path, ".nut") { // a folder with the script
				f.ID, _ = handID(filepath.Dir(s.Path))
			}
			sortAddon(f)
			out = append(out, f)
		}
	}
	for _, f := range out { // the game reports only the newest version of a script
		f.Old = (f.Type == "ai" || f.Type == "gs") && f.Script == nil
	}
	for _, kind := range []string{"scenario", "heightmap"} {
		k := kindNamed(kind)
		d := filepath.Join(a.srv.cfg.OpenTTDDir, filepath.FromSlash(k.dir))
		list, _ := os.ReadDir(d)
		for _, e := range list {
			p := filepath.Join(d, e.Name())
			if strings.HasPrefix(e.Name(), addonSlot) || strings.HasPrefix(e.Name(), ".") || !isFile(p) || !endsWith(e.Name(), k.holds) {
				continue
			}
			f := &addonFile{Type: kind, Name: strings.TrimSuffix(e.Name(), filepath.Ext(e.Name())), Path: p, Own: true, Size: fileSize(p)}
			f.ID, f.MD5 = handID(p)
			sortAddon(f)
			out = append(out, f)
		}
	}
	setups := a.heightOptions()
	for _, f := range out {
		if f.Tags == nil {
			f.Tags = []string{}
		}
		if f.Regions == nil {
			f.Regions = []string{}
		}
		if isMap(f.Type) {
			f.Picture, f.Map = a.srv.pictures.state(f.key()), readMapInfo(f.key())
			if o, ok := setups[f.ID]; ok {
				f.Setup = &o
			}
		}
	}
	slices.SortStableFunc(out, func(x, y *addonFile) int {
		return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
	})
	return out, nil
}

func endsWith(name string, ends []string) bool {
	name = strings.ToLower(name)
	return slices.ContainsFunc(ends, func(e string) bool { return strings.HasSuffix(name, e) })
}

func (a *addonStore) file(ctx context.Context, key string) (*addonFile, []*addonFile, error) {
	list, err := a.files(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, f := range list {
		if f.key() == key {
			return f, list, nil
		}
	}
	return nil, list, codeError("addon_missing")
}

// add remembers a downloaded package.
func (a *addonStore) add(c *catalogueItem, p string, needs []string) error {
	list := slices.DeleteFunc(a.records(), func(f *addonFile) bool { return f.key() == c.key() || f.Path == p })
	return a.save(append(list, &addonFile{Type: c.Type, ID: c.ID, MD5: c.MD5, Name: c.Name, Version: c.Version, URL: c.URL, Text: c.Text, Tags: c.Tags,
		Regions: c.Regions, Kind: c.Kind, Does: c.Does, Size: fileSize(p), Path: p, Needs: needs, At: time.Now().UTC()}))
}

func (a *addonStore) has(c *catalogueItem) bool {
	return slices.ContainsFunc(a.records(), func(f *addonFile) bool { return f.key() == c.key() })
}

// scriptsBusy says that a script other than ours may be in use, so its old version must stay.
func (a *addonStore) scriptsBusy(kind string) bool {
	s := a.srv.game.snapshot()
	if !s.Game.Connected {
		return true
	}
	if strings.HasPrefix(kind, "gs") {
		return !s.Game.Script
	}
	return slices.ContainsFunc(s.Companies, func(c Company) bool { return c.AI })
}

// tidy deletes older versions of what was updated and libraries that nothing needs any more.
func (a *addonStore) tidy() {
	list := a.records()
	newer := func(f *addonFile) bool {
		return slices.ContainsFunc(list, func(x *addonFile) bool { return x.Type == f.Type && x.ID == f.ID && x.At.After(f.At) })
	}
	var gone []*addonFile
	keep := slices.DeleteFunc(slices.Clone(list), func(f *addonFile) bool {
		if strings.HasSuffix(f.Type, "lib") || !newer(f) || !isMap(f.Type) && a.scriptsBusy(f.Type) {
			return false
		}
		gone = append(gone, f)
		return true
	})
	for again := true; again; { // a library may need another one
		again = false
		for i, f := range keep {
			if strings.HasSuffix(f.Type, "lib") && !a.scriptsBusy(f.Type) && !slices.ContainsFunc(keep, func(x *addonFile) bool { return slices.Contains(x.Needs, f.key()) }) {
				gone, keep, again = append(gone, f), slices.Delete(slices.Clone(keep), i, i+1), true
				break
			}
		}
	}
	if len(gone) == 0 {
		return
	}
	if err := a.save(keep); err != nil {
		log.Printf("add-ons: %v", err)
		return
	}
	for _, f := range gone {
		os.Remove(f.Path)
		log.Printf("add-ons: %s %s %s is no longer needed", f.Type, f.Name, f.Version)
	}
}

// remove deletes one add-on that nothing uses.
func (a *addonStore) remove(ctx context.Context, key string) (string, error) {
	f, _, err := a.file(ctx, key)
	if err != nil {
		return "", err
	}
	if f.Fixed || strings.HasSuffix(f.Type, "lib") {
		return "", codeError("addon_fixed")
	}
	if f.Old && a.scriptsBusy(f.Type) {
		return "", detailError{"addon_used", f.Name} // the running game may still need this version
	}
	if !isMap(f.Type) && !f.Old {
		if a.scriptsBusy(f.Type) && a.srv.game.snapshot().Game.Connected {
			run, err := a.runs(ctx)
			if err != nil {
				return "", err
			}
			if run.uses(f) {
				return "", detailError{"addon_used", f.Name}
			}
		}
		next, name := a.next(), f.Script.Name
		if next.uses(f.Type, name) {
			next.AI = slices.DeleteFunc(next.AI, func(s usedScript) bool { return f.Type == "ai" && s.Name == name })
			if f.Type == "gs" {
				next.GS = nil
			}
			if err := a.srv.db.setJSONOption(addonNext, next); err != nil {
				return "", err
			}
		}
	}
	p := f.Path
	if f.Own && strings.HasSuffix(p, ".nut") {
		return "", codeError("addon_folder") // somebody has put a folder there by hand
	}
	if err := os.Remove(p); err != nil {
		return "", err
	}
	if err := a.save(slices.DeleteFunc(a.records(), func(x *addonFile) bool { return x.key() == key })); err != nil {
		return "", err
	}
	a.tidy()
	a.rescan(ctx, f.Type)
	return f.Name, nil
}

// rescan tells the game server about changed files.
func (a *addonStore) rescan(ctx context.Context, kind string) {
	cmd := map[string]string{"ai": "rescan_ai", "ailib": "rescan_ai", "gs": "rescan_game", "gslib": "rescan_game"}[kind]
	if cmd != "" && a.srv.game.connected() {
		if _, err := a.srv.game.rcon(ctx, cmd); err != nil {
			log.Printf("add-ons: %s: %v", cmd, err)
		}
	}
}

/* ---- the catalogue ---- */

func (a *addonStore) list(ctx context.Context, kind string, again bool) (*addonList, error) {
	k := kindNamed(kind)
	if k == nil || k.nr == contentNewGRF {
		return nil, codeError("bad_request")
	}
	a.listing.Lock()
	defer a.listing.Unlock()
	v := a.srv.mods.gameVersion()
	have := a.lists[kind]
	if have != nil && have.version != v {
		have = nil
	}
	if have != nil && time.Since(have.at) < time.Hour && !again {
		return have, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	items, err := listContent(ctx, k.nr, v)
	if err != nil {
		if have != nil && !again {
			return have, nil
		}
		return nil, detailError{"mods_catalogue", err.Error()}
	}
	l := &addonList{items, time.Now().UTC(), v}
	if a.lists == nil {
		a.lists = map[string]*addonList{}
	}
	a.lists[kind] = l
	return l, nil
}

// item finds a map in the lists that are already here, for its picture.
func (a *addonStore) item(key string) *catalogueItem {
	a.listing.Lock()
	defer a.listing.Unlock()
	for _, l := range a.lists {
		for _, c := range l.items {
			if c.key() == key {
				return c
			}
		}
	}
	return nil
}

// updates compares packages from the catalogue with what it offers now.
func (a *addonStore) updates(ctx context.Context) ([]modUpdate, error) {
	out, files := []modUpdate{}, a.records()
	for _, kind := range []string{"ai", "gs", "scenario", "heightmap"} {
		if !slices.ContainsFunc(files, func(f *addonFile) bool { return f.Type == kind }) {
			continue
		}
		l, err := a.list(ctx, kind, true)
		if err != nil {
			return nil, err
		}
		out = append(out, addonUpdates(l.items, files, kind)...)
	}
	return out, nil
}

func addonUpdates(list []*catalogueItem, files []*addonFile, kind string) (out []modUpdate) {
	for _, c := range list {
		here, ours := false, false
		for _, f := range files {
			if f.Type == kind && f.ID == c.ID {
				ours, here = true, here || f.MD5 == c.MD5
			}
		}
		if ours && !here {
			out = append(out, modUpdate{ID: c.ID, MD5: c.MD5, Name: c.Name, Version: c.Version, Content: c.Content, Size: c.Size, Type: kind})
		}
	}
	return out
}

/* ---- scripts of new maps ---- */

func (n *nextScripts) uses(kind, name string) bool {
	return kind == "gs" && n.GS != nil && n.GS.Name == name || kind == "ai" && slices.ContainsFunc(n.AI, func(s usedScript) bool { return s.Name == name })
}

// next returns the choice made here, or what the configuration of the game says.
func (a *addonStore) next() *nextScripts {
	n := &nextScripts{AI: []usedScript{}, Interval: 10}
	a.srv.db.jsonOption(addonNext, n)
	if n.Chosen {
		return n
	}
	b, err := os.ReadFile(filepath.Join(a.srv.cfg.OpenTTDDir, "openttd.cfg"))
	if err != nil {
		return n
	}
	ais, gs := configScripts(b, "ai_players"), configScripts(b, "game_scripts")
	set := a.srv.newGameSettings()
	count, _ := strconv.Atoi(set["difficulty.max_no_competitors"])
	if v, err := strconv.Atoi(set["difficulty.competitors_interval"]); err == nil {
		n.Interval = v
	}
	for _, s := range ais[:min(count, len(ais))] {
		if s.Name != noScript {
			n.AI = append(n.AI, s)
		}
	}
	if len(gs) > 0 && gs[0].Name != noScript {
		n.GS = &gs[0]
	}
	return n
}

// configScripts reads a section with scripts. "none" is a place for a random computer player.
func configScripts(b []byte, section string) (out []usedScript) {
	in := false
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "[") {
			in = l == "["+section+"]"
			continue
		}
		name, value, _ := strings.Cut(l, "=")
		if name = strings.Trim(strings.TrimSpace(name), `"`); in && name != "" && !strings.HasPrefix(name, ";") {
			out = append(out, usedScript{Name: name, Settings: unquote(strings.TrimSpace(value))})
		}
	}
	return out
}

// withSection replaces the contents of a section in a configuration file.
func withSection(b []byte, section string, lines []string) []byte {
	var out []string
	in, done := false, false
	for _, l := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
		if t := strings.TrimSpace(l); strings.HasPrefix(t, "[") {
			if in = t == "["+section+"]"; in {
				if !done {
					out = append(append(append(out, l), lines...), "")
				}
				done = true
				continue
			}
		}
		if !in {
			out = append(out, l)
		}
	}
	if !done {
		out = append(append(out, "", "["+section+"]"), lines...)
	}
	return []byte(strings.TrimRight(strings.Join(out, "\n"), "\n") + "\n")
}

func (s *usedScript) line() string { return strings.TrimRight(iniName(s.Name)+" = "+s.Settings, " ") }

// iniName quotes a name the way the game does.
func iniName(n string) string {
	if strings.ContainsAny(n, " =\t") || strings.HasPrefix(n, "[") {
		return `"` + n + `"`
	}
	return n
}

// write puts scripts into the configuration of the game that is about to be read.
func (n *nextScripts) write(b []byte) []byte {
	ai := []string{}
	for i := 0; i < maxAIs+1 && len(n.AI) > 0; i++ {
		// The game takes the line with the number of the company, and a random script when there is none.
		ai = append(ai, n.AI[i%len(n.AI)].line())
	}
	gs := []string{noScript + " ="}
	if n.GS != nil {
		gs[0] = n.GS.line()
	}
	b = withSection(withSection(b, "ai_players", ai), "game_scripts", gs)
	t := iniSet(string(b), "difficulty", "max_no_competitors", strconv.Itoa(len(n.AI)))
	if len(n.AI) > 0 {
		t = iniSet(iniSet(t, "difficulty", "competitors_interval", strconv.Itoa(n.Interval)), "ai", "ai_in_multiplayer", "true")
	}
	return []byte(t)
}

var settingPair = regexp.MustCompile(`^([^=,"\\]+)=(-?\d{1,10})$`)

// checkScript finds a script and keeps only settings that it knows, inside their limits.
func (a *addonStore) checkScript(ctx context.Context, kind string, want usedScript) (usedScript, error) {
	r, err := a.scan(ctx)
	if err != nil {
		return want, err
	}
	list := r.AI
	if kind == "gs" {
		list = r.GS
	}
	for _, s := range list {
		if s.Name == want.Name {
			text, err := s.settings(want.Settings)
			return usedScript{s.Name, s.Number, text}, err
		}
	}
	return want, detailError{"addon_gone", cleanText(want.Name)}
}

func (s *scriptInfo) settings(text string) (string, error) {
	var out []string
	for _, p := range strings.Split(text, ",") {
		if p == "" {
			continue
		}
		m := settingPair.FindStringSubmatch(p)
		if m == nil {
			return "", codeError("bad_value")
		}
		i := slices.IndexFunc(s.Settings, func(x scriptSetting) bool { return x.Name == m[1] })
		if i < 0 {
			continue // from another version
		}
		n, _ := strconv.Atoi(m[2])
		if n < s.Settings[i].Min || n > s.Settings[i].Max {
			return "", codeError("bad_value")
		}
		out = append(out, m[1]+"="+strconv.Itoa(n))
	}
	return strings.Join(out, ","), nil
}

func (a *addonStore) setNext(ctx context.Context, n nextScripts) error {
	if len(n.AI) > maxAIs || n.Interval < 0 || n.Interval > maxInterval {
		return codeError("bad_value")
	}
	var err error
	for i := range n.AI {
		if n.AI[i], err = a.checkScript(ctx, "ai", n.AI[i]); err != nil {
			return err
		}
	}
	if n.GS != nil {
		s, err := a.checkScript(ctx, "gs", *n.GS)
		if err != nil {
			return err
		}
		n.GS = &s
	}
	if n.AI == nil {
		n.AI = []usedScript{}
	}
	n.Chosen = true
	return a.srv.db.setJSONOption(addonNext, n)
}

/* ---- scripts of the running game ---- */

func (r *runningScripts) uses(f *addonFile) bool {
	if f.Script == nil {
		return false
	}
	if f.Type == "gs" {
		return r.GS != nil && r.GS.Name == f.Script.Name
	}
	for _, s := range r.AI {
		if s != nil && s.Name == f.Script.Name {
			return true
		}
	}
	return false
}

// runs reads scripts of the running game. Only a saved game has them, so it is done once for every change.
func (a *addonStore) runs(ctx context.Context) (*runningScripts, error) {
	a.reading.Lock()
	defer a.reading.Unlock()
	s := a.srv.game.snapshot()
	if !s.Game.Connected {
		return nil, errOffline
	}
	if c := a.srv.client(); s.Game.Version != c.Version {
		return nil, detailError{"mods_version", c.Version}
	}
	key := fmt.Sprint(s.Game.Loads)
	for _, c := range s.Companies {
		if c.AI {
			key += fmt.Sprintf(" %d/%d", c.ID, c.Founded)
		}
	}
	if a.running != nil && a.runKey == key {
		return a.running, nil
	}
	save, err := a.srv.saveAs(ctx, "OpenTTDAdmin-scripts")
	if err != nil {
		return nil, err
	}
	defer os.Remove(save)
	r, err := a.srv.mods.tool(ctx, "read", "OPENTTD_MOD_SAVE="+save)
	if err != nil {
		return nil, err
	}
	if r.Scripts == nil {
		return nil, codeError("bad_request")
	}
	a.running, a.runKey = r.Scripts, key
	return r.Scripts, nil
}

func (a *addonStore) forget() {
	a.reading.Lock()
	a.running = nil
	a.reading.Unlock()
}

func (a *addonStore) aiCompanies() (out []int) {
	for _, c := range a.srv.game.snapshot().Companies {
		if c.AI {
			out = append(out, c.ID)
		}
	}
	return out
}

// startAI founds a company led by a computer player and returns its number.
func (a *addonStore) startAI(ctx context.Context, want usedScript) (int, error) {
	if !a.srv.game.connected() {
		return 0, errOffline
	}
	s, err := a.checkScript(ctx, "ai", want)
	if err != nil {
		return 0, err
	}
	a.rescan(ctx, "ai")
	g, before := a.srv.game, a.aiCompanies()
	if _, err := g.rcon(ctx, "setting ai.ai_in_multiplayer 1"); err != nil {
		return 0, err
	}
	cmd := "start_ai " + quote(s.Name)
	if s.Settings != "" {
		cmd += " " + quote(s.Settings)
	}
	out, err := g.rcon(ctx, cmd)
	if err != nil {
		return 0, err
	}
	if t := strings.TrimSpace(strings.Join(out, "\n")); t != "" {
		return 0, refused(t)
	}
	for range 40 {
		for _, id := range a.aiCompanies() {
			if !slices.Contains(before, id) {
				a.forget()
				return id, nil
			}
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	return 0, codeError("ai_silent")
}

var aiCount = regexp.MustCompile(`'(\d+)'`)

// stopAI deletes a company led by a computer player. The game would replace it when the setting asks for more of them.
func (a *addonStore) stopAI(ctx context.Context, company int) error {
	ais := a.aiCompanies()
	if !slices.Contains(ais, company) {
		return codeError("not_ai")
	}
	g := a.srv.game
	out, err := g.rcon(ctx, "setting difficulty.max_no_competitors")
	if err != nil {
		return err
	}
	if m := aiCount.FindAllStringSubmatch(strings.Join(out, " "), -1); len(m) > 0 {
		if n, _ := strconv.Atoi(m[len(m)-1][1]); n >= len(ais) {
			if _, err := g.rcon(ctx, fmt.Sprintf("setting difficulty.max_no_competitors %d", len(ais)-1)); err != nil {
				return err
			}
		}
	}
	if out, err = g.rcon(ctx, fmt.Sprintf("stop_ai %d", company)); err != nil {
		return err
	}
	if t := strings.Join(out, "\n"); !strings.Contains(t, "stopped") {
		return refused(t)
	}
	a.forget()
	return nil
}

// useScript replaces the game script of the running game. It saves the game, changes the copy and loads it.
func (a *addonStore) useScript(ctx context.Context, want *usedScript) error {
	s := usedScript{Number: -1}
	if want != nil {
		var err error
		if s, err = a.checkScript(ctx, "gs", *want); err != nil {
			return err
		}
	}
	a.rescan(ctx, "gs")
	from, err := a.srv.saveBeforeLoad(ctx)
	if err != nil {
		return err
	}
	if err := changeScript(from, filepath.Join(a.srv.saveDir(false), loadSlot+".sav"), s, true); err != nil {
		return err
	}
	a.forget()
	return a.srv.loadFromSlot(ctx)
}

/* ---- packages ---- */

// openPackage finds the file of a scenario or a height map, alone or in a package.
func openPackage(p string, ends []string) (name string, size int64, in io.ReadCloser, err error) {
	f, err := os.Open(p)
	if err != nil {
		return "", 0, nil, err
	}
	if !strings.HasSuffix(strings.ToLower(p), ".tar") {
		return filepath.Base(p), fileSize(p), f, nil
	}
	for t := tar.NewReader(f); ; {
		h, err := t.Next()
		if err != nil {
			f.Close()
			if errors.Is(err, io.EOF) {
				err = codeError("addon_empty")
			}
			return "", 0, nil, err
		}
		if h.Typeflag == tar.TypeReg && endsWith(h.Name, ends) {
			return path.Base(h.Name), h.Size, struct {
				io.Reader
				io.Closer
			}{t, f}, nil
		}
	}
}

// unpackMap copies the map of a package to a file without an extension and returns the path with it.
func unpackMap(p, kind, to string) (string, error) {
	name, _, in, err := openPackage(p, kindNamed(kind).holds)
	if err != nil {
		return "", err
	}
	defer in.Close()
	to += strings.ToLower(path.Ext(name))
	return to, writeFile(to, in)
}
