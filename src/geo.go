package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// Countries of addresses. The database is stored on this server and addresses are only looked up in
// it, so they are never sent anywhere.

var (
	geoDir    = "/var/lib/OpenTTDAdmin/geo"
	geoSource = "https://github.com/sapics/ip-location-db/releases/download" // public domain (PDDL), new every day
)

const (
	geoName     = "user-country.csv"
	geoOption   = "geo_info"
	maxGeo      = 256 << 20
	maxGeoCount = 5_000_000
	maxGeoAsked = 1000
)

// geoRange is a range of addresses of one country, both ends included.
type geoRange[A any] struct {
	from, to A
	country  [2]byte
}

type geoTable struct {
	v4 []geoRange[uint32]
	v6 []geoRange[[16]byte]
}

func number4(a netip.Addr) uint32 {
	b := a.As4()
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}

// readGeo reads lines with the first address, the last address and the code of the country.
func readGeo(r io.Reader) (*geoTable, error) {
	t := &geoTable{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Split(strings.ReplaceAll(sc.Text(), `"`, ""), ",")
		if len(f) < 3 {
			continue
		}
		c := strings.TrimSpace(f[2])
		from, err1 := netip.ParseAddr(strings.TrimSpace(f[0]))
		to, err2 := netip.ParseAddr(strings.TrimSpace(f[1]))
		if err1 != nil || err2 != nil || from.Is4() != to.Is4() || to.Less(from) || len(c) != 2 || c[0] < 'A' || c[0] > 'Z' || c[1] < 'A' || c[1] > 'Z' {
			continue
		}
		if country := [2]byte{c[0], c[1]}; from.Is4() {
			t.v4 = append(t.v4, geoRange[uint32]{number4(from), number4(to), country})
		} else {
			t.v6 = append(t.v6, geoRange[[16]byte]{from.As16(), to.As16(), country})
		}
		if t.size() > maxGeoCount {
			return nil, errors.New("too many ranges")
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(t.v4, func(a, b geoRange[uint32]) int {
		if a.from < b.from {
			return -1
		} else if a.from > b.from {
			return 1
		}
		return 0
	})
	slices.SortFunc(t.v6, func(a, b geoRange[[16]byte]) int { return bytes.Compare(a.from[:], b.from[:]) })
	t.v4, t.v6 = slices.Clip(t.v4), slices.Clip(t.v6)
	return t, nil
}

func (t *geoTable) size() int { return len(t.v4) + len(t.v6) }

// find returns the code of the country, empty when it is not known.
func (t *geoTable) find(address string) string {
	a, err := netip.ParseAddr(strings.Trim(address, "[]"))
	if t == nil || err != nil {
		return ""
	}
	if a = a.Unmap().WithZone(""); a.Is4() {
		n := number4(a)
		i, exact := slices.BinarySearchFunc(t.v4, n, func(r geoRange[uint32], n uint32) int {
			if r.from < n {
				return -1
			} else if r.from > n {
				return 1
			}
			return 0
		})
		if !exact {
			i--
		}
		if i >= 0 && n <= t.v4[i].to {
			return string(t.v4[i].country[:])
		}
		return ""
	}
	n := a.As16()
	i, exact := slices.BinarySearchFunc(t.v6, n, func(r geoRange[[16]byte], n [16]byte) int { return bytes.Compare(r.from[:], n[:]) })
	if !exact {
		i--
	}
	if i >= 0 && bytes.Compare(n[:], t.v6[i].to[:]) <= 0 {
		return string(t.v6[i].country[:])
	}
	return ""
}

// geoInfo is what is known about the stored database.
type geoInfo struct {
	Checked time.Time `json:"checked"` // the last attempt
	Changed time.Time `json:"changed"` // when the stored one was downloaded
	Sum     string    `json:"sum"`
	Error   string    `json:"error,omitempty"`
	Detail  string    `json:"detail,omitempty"`
}

type geo struct {
	mu      sync.Mutex
	table   *geoTable
	running bool
	min     int // ranges of a complete database
}

func (g *geo) get() *geoTable {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.table
}

func (g *geo) path() string { return filepath.Join(geoDir, "countries.csv") }

// complete says whether both kinds of addresses are there, so that half a file never replaces a good one.
func (g *geo) complete(t *geoTable) bool {
	least := g.min
	if least == 0 {
		least = 20000
	}
	return len(t.v4) >= least && len(t.v6) >= least
}

func (g *geo) load() {
	f, err := os.Open(g.path())
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("countries: %v", err)
		}
		return
	}
	defer f.Close()
	t, err := readGeo(f)
	if err == nil && !g.complete(t) {
		err = errors.New("the file is not complete")
	}
	if err != nil {
		log.Printf("countries: %v", err)
		return
	}
	g.mu.Lock()
	g.table = t
	g.mu.Unlock()
}

var sumForm = regexp.MustCompile(`(?i)\b[0-9a-f]{64}\b`)

// download gets the current database unless it is the stored one and returns its checksum.
func (g *geo) download(ctx context.Context, have string) (string, error) {
	var b bytes.Buffer
	if err := fetch(ctx, geoSource+"/checksum/"+geoName+".sha256", 4096, &b); err != nil {
		return "", err
	}
	sum := strings.ToLower(sumForm.FindString(b.String()))
	if sum == "" {
		return "", updateFail("geo_damaged", errors.New("no checksum"))
	}
	if sum == have && g.get() != nil {
		return sum, nil
	}
	if err := os.MkdirAll(geoDir, 0o700); err != nil {
		return "", updateFail("geo_disk", err)
	}
	f, err := os.CreateTemp(geoDir, "new-*")
	if err != nil {
		return "", updateFail("geo_disk", err)
	}
	defer os.Remove(f.Name())
	defer f.Close()
	h := sha256.New()
	if err := fetch(ctx, geoSource+"/latest/"+geoName, maxGeo, io.MultiWriter(f, h)); err != nil {
		return "", err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != sum {
		return "", updateFail("geo_damaged", fmt.Errorf("checksum %s instead of %s", got[:12], sum[:12]))
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", updateFail("geo_disk", err)
	}
	t, err := readGeo(f)
	if err == nil && !g.complete(t) {
		err = fmt.Errorf("%d and %d ranges", len(t.v4), len(t.v6))
	}
	if err != nil {
		return "", updateFail("geo_damaged", err)
	}
	if err = f.Sync(); err == nil {
		err = os.Rename(f.Name(), g.path())
	}
	if err != nil {
		return "", updateFail("geo_disk", err)
	}
	g.mu.Lock()
	g.table = t
	g.mu.Unlock()
	return sum, nil
}

func (s *store) geoPlan() *checkPlan {
	p := &checkPlan{Every: "week", Day: 1, Time: "04:30"}
	s.jsonOption("check_plan_geo", p)
	return p
}

// updateGeo updates the database in the background. It reports false when that already runs.
func (s *server) updateGeo(ctx context.Context) bool {
	s.geo.mu.Lock()
	if s.geo.running {
		s.geo.mu.Unlock()
		return false
	}
	s.geo.running = true
	s.geo.mu.Unlock()
	s.hub.broadcast("updates", nil)
	go func() {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		info := &geoInfo{}
		s.db.jsonOption(geoOption, info)
		sum, err := s.geo.download(ctx, info.Sum)
		stopped := errors.Is(ctx.Err(), context.Canceled)
		info.Checked, info.Error, info.Detail = time.Now().UTC(), "", ""
		changed := err == nil && (sum != info.Sum || info.Changed.IsZero())
		if err != nil {
			info.Error, info.Detail = "geo_damaged", err.Error()
			var u *updateError
			if errors.As(err, &u) {
				info.Error, info.Detail = u.code, u.detail
			}
			log.Printf("countries: %v", err)
		} else if changed {
			info.Sum, info.Changed = sum, info.Checked
			log.Printf("countries: %d ranges of addresses", s.geo.get().size())
		}
		if !stopped {
			if err := s.db.setJSONOption(geoOption, info); err != nil {
				log.Printf("countries: %v", err)
			}
		}
		s.geo.mu.Lock()
		s.geo.running = false
		s.geo.mu.Unlock()
		s.hub.broadcast("updates", nil)
		if err == nil {
			s.hub.broadcast("countries", nil)
		}
	}()
	return true
}

// planGeo updates the database when its time has come, and at once when there is none.
func (s *server) planGeo(ctx context.Context, now time.Time) {
	info := &geoInfo{}
	s.db.jsonOption(geoOption, info)
	var last *found
	if !info.Checked.IsZero() && (s.geo.get() != nil || info.Error != "") {
		last = &found{Time: info.Checked, Error: info.Error}
	}
	plan := s.db.geoPlan()
	if s.geo.get() == nil && plan.Every != "off" && last == nil || plan.due(now, last) {
		s.updateGeo(ctx)
	}
}

func (s *server) geoStatus() map[string]any {
	info := &geoInfo{}
	s.db.jsonOption(geoOption, info)
	s.geo.mu.Lock()
	defer s.geo.mu.Unlock()
	out := map[string]any{"plan": s.db.geoPlan(), "running": s.geo.running, "error": info.Error, "detail": info.Detail, "ranges": 0}
	if !info.Checked.IsZero() {
		out["checked"] = info.Checked
	}
	if s.geo.table != nil {
		out["ranges"] = s.geo.table.size()
		if !info.Changed.IsZero() {
			out["changed"] = info.Changed
		}
	}
	return out
}

// localAddress says whether an address is from the own network, where countries make no sense.
func localAddress(address string) bool {
	ip, err := netip.ParseAddr(strings.Trim(address, "[]"))
	ip = ip.Unmap()
	return err == nil && (ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast())
}

// postCountries returns the countries of addresses, "local" for the own network, without those that are not known.
func (s *server) postCountries(w http.ResponseWriter, r *http.Request, _ *Admin) {
	var in struct{ IPs []string }
	if !readJSON(w, r, &in) {
		return
	}
	if len(in.IPs) > maxGeoAsked {
		fail(w, http.StatusBadRequest, "bad_request")
		return
	}
	t, out := s.geo.get(), map[string]string{}
	for _, ip := range in.IPs {
		if localAddress(ip) {
			out[ip] = "local"
		} else if c := t.find(ip); c != "" {
			out[ip] = c
		}
	}
	reply(w, out)
}
