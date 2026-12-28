package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"log"
	"math"
	"math/bits"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Scenarios and height maps: their pictures and starting a game from them.

// mapInfo is what the picture was made from, shown next to it.
type mapInfo struct {
	X          int      `json:"x"` // tiles of a scenario, pixels of a height map
	Y          int      `json:"y"`
	Year       int      `json:"year,omitempty"`
	Climate    int      `json:"climate"`
	Towns      int      `json:"towns,omitempty"`
	Industries int      `json:"industries,omitempty"`
	Companies  int      `json:"companies,omitempty"`
	Mods       []string `json:"mods,omitempty"`
}

const (
	mapInfoEnd  = "-i.json"
	maxMapFile  = 512 << 20
	maxMapImage = 16384 // pixels on a side
)

func readMapInfo(key string) *mapInfo {
	b, err := os.ReadFile(picturePath(key, mapInfoEnd))
	if err != nil {
		return nil
	}
	var i mapInfo
	if json.Unmarshal(b, &i) != nil {
		return nil
	}
	return &i
}

// drawMap makes the picture of a scenario or a height map. A package that is not on the server is downloaded for it.
func (p *pictures) drawMap(ctx context.Context, dir, key string) (found bool, err error) {
	a := &p.srv.addons
	kind, from := "", ""
	if f, _, err := a.file(ctx, key); err == nil && isMap(f.Type) {
		kind, from = f.Type, f.Path
	} else if c := a.item(key); c != nil && isMap(c.Type) {
		if err := roomFor(c.Size); err != nil {
			return true, err
		}
		if from, err = fetchContent(ctx, c, dir); err != nil {
			return true, err
		}
		keepReadme(key, from)
		kind = c.Type
	} else {
		return false, nil
	}
	img, info, err := p.srv.overview(ctx, dir, kind, from)
	if err != nil {
		if ctx.Err() != nil {
			return true, ctx.Err()
		}
		log.Printf("picture of %s %s: %v", kind, key, err)
		return true, os.WriteFile(picturePath(key, noPicture), nil, 0600)
	}
	b, _ := json.Marshal(info)
	if err := os.WriteFile(picturePath(key, mapInfoEnd), b, 0600); err != nil {
		return true, err
	}
	for _, x := range []struct {
		end  string
		w, h int
	}{{"-l.png", 1280, 800}, {"-s.png", 480, 270}} { // the small one is last, it says that all is ready
		tmp := filepath.Join(dir, "out"+x.end)
		if err := writePicture(tmp, fitted(img, x.w, x.h)); err != nil {
			return true, err
		}
		if err := os.Rename(tmp, picturePath(key, x.end)); err != nil {
			return true, err
		}
	}
	os.Remove(picturePath(key, noPicture))
	return true, nil
}

// overview draws a map from above, one pixel for a tile or for a few of them.
func (s *server) overview(ctx context.Context, dir, kind, from string) (image.Image, *mapInfo, error) {
	p, err := unpackMap(from, kind, filepath.Join(dir, "map"))
	if err != nil {
		return nil, nil, err
	}
	defer os.Remove(p)
	if kind == "heightmap" {
		h, w, tall, err := readHeights(p)
		if err != nil {
			return nil, nil, err
		}
		return relief(h, w, tall), &mapInfo{X: w, Y: tall}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	out := filepath.Join(dir, "raw.png")
	res, err := s.mods.tool(ctx, "overview", "OPENTTD_MOD_SAVE="+p, "OPENTTD_MOD_OUT="+out)
	if err != nil {
		return nil, nil, err
	}
	if res.Map == nil {
		return nil, nil, codeError("not_a_map")
	}
	for _, m := range res.Mods {
		res.Map.Mods = append(res.Map.Mods, m.Name)
	}
	f, err := os.Open(out)
	if err != nil {
		return nil, nil, err
	}
	defer os.Remove(out)
	defer f.Close()
	img, err := png.Decode(bufio.NewReader(f))
	return img, res.Map, err
}

func writePicture(p string, img image.Image) error {
	f, err := os.OpenFile(p, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// fitted scales a picture so that it fits into a box and keeps its shape.
func fitted(src image.Image, w, h int) *image.NRGBA {
	b := src.Bounds()
	k := math.Min(float64(w)/float64(b.Dx()), float64(h)/float64(b.Dy()))
	dw, dh := max(1, int(float64(b.Dx())*k)), max(1, int(float64(b.Dy())*k))
	out := image.NewNRGBA(image.Rect(0, 0, dw, dh))
	for y := range dh {
		y0 := y * b.Dy() / dh
		y1 := max(y0+1, (y+1)*b.Dy()/dh)
		for x := range dw {
			x0 := x * b.Dx() / dw
			x1 := max(x0+1, (x+1)*b.Dx()/dw)
			var r, g, bl, n uint32
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					cr, cg, cb, _ := src.At(b.Min.X+sx, b.Min.Y+sy).RGBA()
					r, g, bl, n = r+cr>>8, g+cg>>8, bl+cb>>8, n+1
				}
			}
			out.SetNRGBA(x, y, color.NRGBA{uint8(r / n), uint8(g / n), uint8(bl / n), 255})
		}
	}
	return out
}

/* ---- height maps ---- */

// readHeights reads a PNG or BMP picture as heights from 0 to 255. Large ones are made smaller while they are read.
func readHeights(p string) (h *image.Gray, w, tall int, err error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, 0, 0, err
	}
	defer f.Close()
	var img image.Image
	if strings.HasSuffix(p, ".bmp") {
		img, err = decodeBMP(io.LimitReader(f, maxMapFile))
	} else {
		var c image.Config
		if c, err = png.DecodeConfig(bufio.NewReader(f)); err != nil {
			return nil, 0, 0, codeError("not_a_map")
		}
		if c.Width > maxMapImage || c.Height > maxMapImage || c.Width*c.Height > 1<<27 {
			return nil, 0, 0, codeError("mod_big")
		}
		if _, err = f.Seek(0, io.SeekStart); err == nil {
			img, err = png.Decode(bufio.NewReader(f))
		}
	}
	if err != nil {
		return nil, 0, 0, codeError("not_a_map")
	}
	b := img.Bounds()
	w, tall = b.Dx(), b.Dy()
	if w < 1 || tall < 1 {
		return nil, 0, 0, codeError("not_a_map")
	}
	step := max(1, (max(w, tall)+1279)/1280)
	h = image.NewGray(image.Rect(0, 0, max(1, w/step), max(1, tall/step)))
	pal, _ := img.(*image.Paletted)
	for y := range h.Rect.Dy() {
		for x := range h.Rect.Dx() {
			sx, sy := b.Min.X+x*step, b.Min.Y+y*step
			if pal != nil && len(pal.Palette) == 0 {
				continue
			}
			r, g, bl, _ := img.At(sx, sy).RGBA()
			h.SetGray(x, y, color.Gray{uint8((r*19595 + g*38470 + bl*7471 + 1<<15) >> 24)}) // the same weights as in the game
		}
	}
	return h, w, tall, nil
}

var errBMP = errors.New("unknown kind of BMP")

// decodeBMP reads pictures without compression, which is how height maps are stored.
func decodeBMP(r io.Reader) (image.Image, error) {
	b, err := io.ReadAll(r)
	if err != nil || len(b) < 54 || string(b[:2]) != "BM" {
		return nil, errBMP
	}
	u32 := func(i int) int { return int(int32(binary.LittleEndian.Uint32(b[i:]))) }
	at, head, w, h := u32(10), u32(14), u32(18), u32(22)
	depth, packed, colours := int(binary.LittleEndian.Uint16(b[28:])), u32(30), u32(46)
	down := h < 0
	if down {
		h = -h
	}
	if packed != 0 && !(packed == 3 && depth == 32) || w < 1 || h < 1 || w > maxMapImage || h > maxMapImage || head < 40 || at < 0 {
		return nil, errBMP
	}
	line := (w*depth + 31) / 32 * 4
	if at+line*h > len(b) {
		return nil, errBMP
	}
	var pal color.Palette
	if depth <= 8 {
		if colours <= 0 || colours > 1<<depth {
			colours = 1 << depth
		}
		for i := 0; i < colours && 14+head+i*4+4 <= len(b); i++ {
			c := b[14+head+i*4:]
			pal = append(pal, color.NRGBA{c[2], c[1], c[0], 255})
		}
	}
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		row := b[at+line*y:]
		to := h - 1 - y
		if down {
			to = y
		}
		for x := range w {
			switch depth {
			case 1, 4, 8:
				v := int(row[x*depth/8]) >> (8 - depth - x*depth%8) & (1<<depth - 1)
				if v < len(pal) {
					out.Set(x, to, pal[v])
				}
			case 24, 32:
				c := row[x*depth/8:]
				out.SetNRGBA(x, to, color.NRGBA{c[2], c[1], c[0], 255})
			default:
				return nil, errBMP
			}
		}
	}
	return out, nil
}

var heightColours = []struct {
	at      float64
	r, g, b float64
}{{0, 104, 146, 78}, {0.18, 132, 164, 90}, {0.4, 176, 172, 110}, {0.62, 160, 128, 88}, {0.82, 150, 136, 126}, {1, 244, 246, 248}}

// relief colours heights like a map and lights them from the top left corner.
func relief(h *image.Gray, _, _ int) image.Image {
	w, tall := h.Rect.Dx(), h.Rect.Dy()
	out := image.NewNRGBA(h.Rect)
	top := 1
	for _, v := range h.Pix {
		top = max(top, int(v))
	}
	at := func(x, y int) float64 { return float64(h.GrayAt(min(max(x, 0), w-1), min(max(y, 0), tall-1)).Y) }
	for y := range tall {
		for x := range w {
			v := at(x, y)
			if v < 1 {
				out.SetNRGBA(x, y, color.NRGBA{52, 98, 158, 255})
				continue
			}
			k, i := v/float64(top), 1
			for i < len(heightColours)-1 && k > heightColours[i].at {
				i++
			}
			lo, hi := heightColours[i-1], heightColours[i]
			f := (k - lo.at) / (hi.at - lo.at)
			light := (at(x+1, y+1) - at(x-1, y-1)) * -1
			light = math.Max(-46, math.Min(46, light*3.2*float64(max(w, tall))/900))
			mix := func(a, b float64) uint8 { return uint8(math.Max(0, math.Min(255, a+(b-a)*f+light*-1))) }
			out.SetNRGBA(x, y, color.NRGBA{mix(lo.r, hi.r), mix(lo.g, hi.g), mix(lo.b, hi.b), 255})
		}
	}
	return out
}

// heightOption says how a height map becomes a map of the game.
type heightOption struct {
	X      int `json:"x"` // 6 is 64 tiles, 12 is 4096
	Y      int `json:"y"`
	Turn   int `json:"turn"`   // rotation: 0 to the left, 1 to the right
	Height int `json:"height"` // of the highest place
}

func (o *heightOption) valid() bool {
	return o.X >= 6 && o.X <= 12 && o.Y >= 6 && o.Y <= 12 && (o.Turn == 0 || o.Turn == 1) && o.Height >= 1 && o.Height <= 255
}

func (a *addonStore) heightOptions() map[string]heightOption {
	m := map[string]heightOption{}
	a.srv.db.jsonOption(addonMaps, &m)
	return m
}

// heightDefault chooses a size with the shape of the picture. The game turns it by 90 degrees.
func heightDefault(i *mapInfo) heightOption {
	o := heightOption{X: 9, Y: 9, Height: 30}
	if i != nil && i.X > 0 && i.Y > 0 {
		near := func(n int) int { return min(max(bits.Len(uint(n)*3/4), 6), 11) }
		o.X, o.Y = near(i.X), near(i.Y)
	}
	return o
}

/* ---- starting ---- */

var listLine = regexp.MustCompile(`^(\d+)\) (.*)$`)

// loadMap copies a map to its place and lets the game load it.
func (s *server) loadMap(ctx context.Context, kind, from string) error {
	dir := filepath.Join(s.cfg.OpenTTDDir, "scenario")
	if kind == "heightmap" {
		dir = filepath.Join(dir, "heightmap")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	for _, e := range kindNamed(kind).holds { // one of the last game may have another ending
		os.Remove(filepath.Join(dir, addonSlot+e))
	}
	p, err := unpackMap(from, kind, filepath.Join(dir, addonSlot))
	if err != nil {
		return err
	}
	os.Chmod(p, 0644)
	list, load := "list_scenarios", "load_scenario "
	if kind == "heightmap" {
		list, load = "list_heightmaps", "load_heightmap "
	}
	out, err := s.game.rcon(ctx, list)
	if err != nil {
		return err
	}
	nr := ""
	for _, l := range out {
		if m := listLine.FindStringSubmatch(strings.TrimSpace(l)); m != nil && strings.HasPrefix(m[2], addonSlot) {
			nr = m[1]
		}
	}
	if nr == "" {
		return codeError("addon_unseen")
	}
	out, err = s.game.rcon(ctx, load+nr)
	if err != nil {
		log.Printf("start of a map: %v", err) // the game may leave without an answer
		return nil
	}
	if t := strings.Join(out, "\n"); errorLine.MatchString(t) {
		return refused(t)
	}
	return nil
}

// playMap starts a new game from a scenario or a height map.
func (a *addonStore) playMap(ctx context.Context, f *addonFile, o *heightOption) error {
	s := a.srv
	if !s.game.connected() {
		return errOffline
	}
	if s.mods.working() {
		return codeError("mods_busy")
	}
	if f.Type == "scenario" {
		if err := a.tryScenario(ctx, f); err != nil {
			return err
		}
		return s.loadMap(ctx, f.Type, f.Path)
	}
	all := a.heightOptions()
	if o == nil {
		x, ok := all[f.ID]
		if !ok {
			x = heightDefault(f.Map)
		}
		o = &x
	}
	if !o.valid() {
		return codeError("bad_value")
	}
	all[f.ID] = *o
	if err := s.db.setJSONOption(addonMaps, all); err != nil {
		return err
	}
	// The size of a random map stays as it was.
	names := []string{"game_creation.map_x", "game_creation.map_y", "game_creation.heightmap_rotation", "game_creation.heightmap_height"}
	was := s.newGameSettings()
	for i, v := range []int{o.X, o.Y, o.Turn, o.Height} {
		out, err := s.game.rcon(ctx, "setting_newgame "+names[i]+" "+strconv.Itoa(v))
		if err != nil {
			return err
		}
		if t := strings.Join(out, "\n"); errorLine.MatchString(t) {
			return refused(t)
		}
	}
	loads := s.game.snapshot().Game.Loads
	err := s.mods.prepareNew(ctx)
	if err == nil {
		err = s.loadMap(ctx, f.Type, f.Path)
	}
	back := func(ctx context.Context) {
		for _, n := range names[:2] {
			if v, e := strconv.Atoi(was[n]); e == nil {
				s.game.rcon(ctx, "setting_newgame "+n+" "+strconv.Itoa(v))
			}
		}
		s.game.rcon(ctx, "saveconfig")
	}
	if err != nil {
		back(ctx)
		return err
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		for ctx.Err() == nil {
			if g := s.game.snapshot().Game; g.Connected && g.Loads != loads && g.Date != "" {
				back(ctx)
				return
			}
			time.Sleep(time.Second)
		}
	}()
	return nil
}

// tryScenario loads a scenario in the separate copy, because the server would end up without a game
// when a mod is missing.
func (a *addonStore) tryScenario(ctx context.Context, f *addonFile) error {
	if a.srv.game.snapshot().Game.Version != a.srv.client().Version {
		return nil
	}
	dir, err := os.MkdirTemp("", "openttdadmin-map-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	p, err := unpackMap(f.Path, f.Type, filepath.Join(dir, "map"))
	if err != nil {
		return err
	}
	if !strings.HasSuffix(p, ".scn") {
		return nil // files of the original game, the separate copy does not read them
	}
	res, err := a.srv.mods.tool(ctx, "read", "OPENTTD_MOD_SAVE="+p)
	if err == nil {
		return nil
	}
	if res != nil {
		var gone []string
		for _, m := range res.Mods {
			if m.Missing {
				gone = append(gone, fmt.Sprintf("%s (%s)", m.Name, m.ID))
			}
		}
		if len(gone) > 0 {
			return detailError{"scenario_mods", strings.Join(gone, ", ")}
		}
	}
	return err
}

/* ---- maps for the rule that changes the map by itself ---- */

var mapSource = regexp.MustCompile(`^(scenario|heightmap):([0-9A-F]{8})$`)

// sourceFile finds what a rule starts from. The newest version is used.
func (a *addonStore) sourceFile(ctx context.Context, from string) (*addonFile, error) {
	m := mapSource.FindStringSubmatch(from)
	if m == nil {
		return nil, codeError("bad_name")
	}
	list, err := a.files(ctx)
	if err != nil {
		return nil, err
	}
	var best *addonFile
	for _, f := range list {
		if f.Type == m[1] && f.ID == m[2] && (best == nil || f.At.After(best.At)) {
			best = f
		}
	}
	if best == nil {
		return nil, codeError("addon_missing")
	}
	return best, nil
}
