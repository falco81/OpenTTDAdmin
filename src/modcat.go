package main

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Categories, regions and order of the catalogue, and updates of mods.

// modKinds translates the classification in BaNaNaS to categories of the web page.
var modKinds = map[string]string{
	"train": "trains", "road-vehicle": "road", "ship": "ships", "aircraft": "aircraft", "vehicle": "mixed", "mixed": "mixed",
	"rail-infra": "rails", "signal": "rails", "rail-station": "stations", "road-infra": "roads", "road-stop": "roads",
	"bridge": "bridges", "airport": "docks", "water-infra": "docks", "industry": "industry", "economy": "industry",
	"town": "towns", "townname": "names", "object": "objects", "landscape": "landscape", "gui": "gui", "unknown": "other",
}

// modTraits are tags that are neither a category nor a region.
var modTraits = []string{"8bpp", "32bpp", "has-high-res", "has-sound-effects"}

// wellKnown are popular mods, shown first. The IDs stay the same in all versions.
var wellKnown = strings.Fields(`F1250009 43411223 9787EAFE 414E0201 44440A01 4F472B31 4F472B32 4F472B33 4F472B34 43415000 564E0101
	48410101 52571203 4A430002 74677462 4D530102 4D530105 55464990 43485054 57415332 414B4108 44441000 FBFB0601 44440302
	54574607 5457460A 42531320 4A44A1E1 56430001 41533031 4A4D0101 444E0800 56420303 4A448807 41501202 46727806 52455300 47475154`)

// sortOut fills in what the page needs to know about an item.
func (c *catalogueItem) sortOut() {
	if k := kindNumber(c.kind); k != nil && k.nr != contentNewGRF {
		c.sortAddon()
		return
	}
	c.Kind = "other"
	for _, t := range c.Tags {
		if k := modKinds[t]; k != "" {
			c.Kind = k
		} else if !slices.Contains(modTraits, t) {
			c.Regions = append(c.Regions, t)
		}
	}
	name, text := strings.ToLower(c.Name), strings.ToLower(c.Text[:min(len(c.Text), 200)])
	for _, w := range []string{"(old)", "obsolete", "deprecated", "unsupported", "superseded", "discontinued"} {
		c.Old = c.Old || strings.Contains(name, w) || strings.Contains(text, w)
	}
	c.rank = slices.Index(wellKnown, c.ID)
	if c.rank < 0 || c.Old {
		c.rank = 1000
	}
}

func plainName(s string) string {
	return strings.TrimLeft(strings.ToLower(s), " .,-_!?*([{<'\"#~+")
}

type catalogueQuery struct {
	Words            []string
	Kind, Region, By string
	Old              bool
}

func (q *catalogueQuery) matches(c *catalogueItem) bool {
	text := strings.ToLower(c.Name + " " + c.Text + " " + strings.Join(c.Tags, " "))
	return (q.Old || !c.Old) && !slices.ContainsFunc(q.Words, func(w string) bool { return !strings.Contains(text, w) })
}

// pick returns matching items in their order, with numbers of items in categories and regions.
func (q *catalogueQuery) pick(list []*catalogueItem) (out []*catalogueItem, kinds, regions map[string]int) {
	kinds, regions = map[string]int{}, map[string]int{}
	for _, c := range list {
		if !q.matches(c) {
			continue
		}
		in := q.Region == "" || slices.Contains(c.Regions, q.Region)
		if in {
			kinds[c.Kind]++
			kinds["all"]++
			if c.rank < 1000 {
				kinds["known"]++
			}
		}
		if q.Kind == "" || q.Kind == c.Kind || q.Kind == "known" && c.rank < 1000 {
			for _, r := range c.Regions {
				regions[r]++
			}
			if in {
				out = append(out, c)
			}
		}
	}
	first := func(c *catalogueItem) int { // names before descriptions
		n := strings.ToLower(c.Name)
		if slices.ContainsFunc(q.Words, func(w string) bool { return !strings.Contains(n, w) }) {
			return 1
		}
		return 0
	}
	slices.SortStableFunc(out, func(a, b *catalogueItem) int {
		if q.By == "size" {
			return cmp.Compare(a.Size, b.Size)
		}
		if n := cmp.Compare(first(a), first(b)); n != 0 {
			return n
		}
		if q.By != "name" && a.rank != b.rank {
			return cmp.Compare(a.rank, b.rank)
		}
		return cmp.Compare(plainName(a.Name), plainName(b.Name))
	})
	return out, kinds, regions
}

func (s *server) getModCatalogue(w http.ResponseWriter, r *http.Request, _ *Admin) {
	q := r.URL.Query()
	cq := catalogueQuery{Words: strings.Fields(strings.ToLower(q.Get("q"))), Kind: q.Get("kind"), Region: q.Get("region"), By: q.Get("by"), Old: q.Get("old") == "1"}
	if kind := q.Get("type"); kind != "" && kind != "newgrf" {
		s.getAddonCatalogue(w, r, kind, &cq)
		return
	}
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
	items, kinds, regions := cq.pick(list)
	from, _ := strconv.Atoi(q.Get("from"))
	from = max(0, min(from, len(items)))
	type row struct {
		*catalogueItem
		State   string `json:"state"`
		Picture string `json:"picture"`
		Auto    bool   `json:"auto"` // small enough to be downloaded just for its picture
	}
	rows := []row{}
	for _, c := range items[from:min(len(items), from+24)] {
		x := row{c, "", s.pictures.state(c.key()), c.Size <= pictureAuto}
		for _, f := range files {
			if f.key() == c.key() {
				x.State, x.Auto = "have", true
				break
			} else if f.ID == c.ID {
				x.State = "update"
			}
		}
		rows = append(rows, x)
	}
	s.mods.mu.Lock()
	listed, forVersion := s.mods.listed, s.mods.listedFor
	s.mods.mu.Unlock()
	reply(w, map[string]any{"total": len(items), "all": len(list), "kinds": kinds, "regions": regions, "items": rows, "listed": listed, "version": forVersion})
}

/* ---- updates ---- */

// modUpdate is a mod on the server that has another version in the catalogue.
type modUpdate struct {
	ID      string `json:"id"`
	MD5     string `json:"md5"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Content uint32 `json:"content"`
	Size    uint32 `json:"size"`
	Type    string `json:"type,omitempty"` // of an add-on that is not a mod
}

// unfitMods are IDs of mods from the catalogue that it does not offer for this version of the game.
func unfitMods(list []*catalogueItem, files []*modFile, official map[string]bool) []string {
	out := []string{}
	for _, f := range files {
		if official[f.key()] && !slices.Contains(out, f.ID) && !slices.ContainsFunc(list, func(c *catalogueItem) bool { return c.ID == f.ID }) {
			out = append(out, f.ID)
		}
	}
	return out
}

func modUpdates(list []*catalogueItem, files []*modFile, official map[string]bool) []modUpdate {
	out := []modUpdate{}
	for _, c := range list {
		here, ours := false, false
		for _, f := range files {
			if f.ID == c.ID {
				here = here || f.MD5 == c.MD5
				ours = ours || official[f.key()]
			}
		}
		if ours && !here {
			out = append(out, modUpdate{ID: c.ID, MD5: c.MD5, Name: c.Name, Version: c.Version, Content: c.Content, Size: c.Size})
		}
	}
	return out
}

// checkMods compares the files on the server with the catalogue for the version of the game.
func (m *mods) checkMods(ctx context.Context) ([]modUpdate, []string, string, error) {
	files, err := m.scan(ctx)
	if err != nil {
		return nil, nil, "", err
	}
	v := m.gameVersion()
	if len(files) == 0 {
		return []modUpdate{}, nil, v, nil
	}
	list, err := m.list(ctx, true)
	if err != nil {
		return nil, nil, v, err
	}
	known, err := knownContent(ctx, files)
	if err != nil {
		return nil, nil, v, detailError{"mods_catalogue", err.Error()}
	}
	m.mu.Lock()
	m.official = known
	for _, f := range files {
		if !known[f.key()] {
			m.official[f.key()] = false
		}
	}
	m.mu.Unlock()
	return modUpdates(list, files, known), unfitMods(list, files, known), v, nil
}

// gameVersion is the version for which the catalogue is asked.
func (m *mods) gameVersion() string {
	v := m.srv.game.snapshot().Game.Version
	if !gameVersionForm.MatchString(v) {
		v = m.srv.installed.get(context.Background(), m.srv.cfg)
	}
	if !gameVersionForm.MatchString(v) {
		v = clientVersion
	}
	return v
}

// getModCompat tells what authors of the used mods say about another version of OpenTTD.
func (s *server) getModCompat(w http.ResponseWriter, r *http.Request, _ *Admin) {
	v := r.URL.Query().Get("version")
	if !gameVersionForm.MatchString(v) {
		fail(w, http.StatusBadRequest, "bad_request")
		return
	}
	next, _, err := s.mods.wanted()
	if err != nil {
		oops(w, err)
		return
	}
	run := []gameMod{}
	if s.game.snapshot().Game.Connected {
		if run, err = activeMods(r.Context(), s.cfg.GameAddr); err != nil {
			modFail(w, err)
			return
		}
	}
	type row struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		Run   bool   `json:"run"`
		New   bool   `json:"new"`
		State string `json:"state"` // ok, update, gone or own
	}
	rows, at := []*row{}, map[string]*row{}
	files := []*modFile{}
	for i, list := range [][]gameMod{run, next} {
		for _, g := range list {
			x := at[g.key()]
			if x == nil {
				x = &row{ID: g.ID, Name: g.Name}
				at[g.key()] = x
				rows = append(rows, x)
				files = append(files, &modFile{ID: g.ID, MD5: g.MD5})
			}
			x.Run, x.New = x.Run || i == 0, x.New || i == 1
		}
	}
	if len(rows) == 0 {
		reply(w, rows)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	known, err := knownContent(ctx, files)
	var list []*catalogueItem
	if err == nil {
		list, err = listContent(ctx, contentNewGRF, v)
	}
	if err != nil {
		modFail(w, detailError{"mods_catalogue", err.Error()})
		return
	}
	for key, x := range at {
		x.State = "own"
		if known[key] {
			x.State = "gone"
		}
		for _, c := range list {
			if c.key() == key {
				x.State = "ok"
			} else if c.ID == x.ID && x.State != "ok" {
				x.State = "update"
			}
		}
	}
	reply(w, rows)
}

/* ---- switching on what was downloaded ---- */

// mergeMods puts mods into a list. A mod that is there in another version is replaced and keeps its settings.
// Others are added at the end, unless only replacing was asked for.
func mergeMods(list, add []gameMod, onlyReplace bool) ([]gameMod, bool) {
	out, changed := slices.Clone(list), false
	for _, a := range add {
		i := slices.IndexFunc(out, func(m gameMod) bool { return m.ID == a.ID })
		if i >= 0 {
			if out[i].MD5 != a.MD5 {
				a.Params = out[i].Params
				out[i], changed = a, true
			}
		} else if !onlyReplace {
			out, changed = append(out, a), true
		}
	}
	return out, changed
}

// useMods puts downloaded mods into a list. What they need comes before them, and only if they are used.
func useMods(list, roots, needs []gameMod, onlyReplace bool) ([]gameMod, bool) {
	needs = slices.DeleteFunc(slices.Clone(needs), func(n gameMod) bool {
		return slices.ContainsFunc(roots, func(r gameMod) bool { return r.ID == n.ID })
	})
	if _, changed := mergeMods(list, roots, onlyReplace); !changed {
		return list, false
	}
	first := []gameMod{}
	for _, n := range needs {
		if !slices.ContainsFunc(list, func(m gameMod) bool { return m.ID == n.ID }) {
			first = append(first, n)
		}
	}
	list, _ = mergeMods(list, needs, true)
	if onlyReplace {
		list = append(first, list...)
	} else {
		list = append(slices.Clone(list), first...)
	}
	list, _ = mergeMods(list, roots, onlyReplace)
	return list, true
}

// setNext tries a list for new maps and stores it. Settings of mods that left it are remembered.
func (m *mods) setNext(ctx context.Context, list []gameMod) ([]gameMod, *modResult, error) {
	list, err := m.known(ctx, list, true)
	if err != nil {
		return nil, nil, err
	}
	res, err := m.try(ctx, list)
	if err != nil {
		return nil, nil, err
	}
	b, err := json.Marshal(list)
	if err != nil {
		return nil, nil, err
	}
	m.remember(list)
	return list, res, m.srv.db.setOption(modsOption, string(b))
}

func (m *mods) remember(list []gameMod) {
	p := map[string][]uint32{}
	m.srv.db.jsonOption(modParams, &p)
	for _, x := range list {
		p[x.ID] = x.Params
	}
	m.srv.db.setJSONOption(modParams, p)
}
