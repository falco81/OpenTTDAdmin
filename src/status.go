package main

import (
	"bufio"
	"context"
	"io/fs"
	"log"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Performance of the game and of the server. A sample is taken every few seconds, and one line
// with the averages of each minute goes to the database.

const sampleEvery = 10 * time.Second

// Each question to the game leaves a line in its log, so it is asked less often while nobody looks.
const askGameEvery = 30 * time.Second

// statusColumns are the stored figures, in the order of the table status_history. Percentages of
// processes count one processor core as 100. Names ending in _max and _min hold the extremes.
var statusColumns = []string{
	"speed", "speed_min", "tick", "tick_max", // game: percent of the full speed, milliseconds per tick
	"t_station", "t_train", "t_road", "t_ship", "t_aircraft", "t_land", "t_link", "t_script",
	"players", "vehicles", "game_cpu", "game_mem",
	"cpu", "cpu_max", "cpu_wait", "cpu_steal", "load1", "mem", "swap",
	"disk", "disk_read", "disk_write", "net_in", "net_out",
	"app_cpu", "app_mem", "db_cpu", "db_mem",
}

type figures map[string]float64

type fileSystem struct {
	Path  string `json:"path"`
	Total uint64 `json:"total"`
	Used  uint64 `json:"used"`
}

// statusNow is the newest sample with everything that needs no history.
type statusNow struct {
	Time      time.Time    `json:"time"`
	Values    figures      `json:"values"`
	Cores     []float64    `json:"cores"`
	Load      [3]float64   `json:"load"`
	MemTotal  float64      `json:"memTotal"`
	SwapTotal float64      `json:"swapTotal"`
	Expected  float64      `json:"expected"` // ticks per second at full speed
	Rate      float64      `json:"rate"`
	Disks     []fileSystem `json:"disks"`
	GameSince int64        `json:"gameSince"`
	Threads   int          `json:"threads"`
	BootTime  int64        `json:"bootTime"`
	OS        string       `json:"os"`
	Kernel    string       `json:"kernel"`
	Processor string       `json:"processor"`
	DBVersion string       `json:"dbVersion"`
	DBSize    float64      `json:"dbSize"`
	SavesSize float64      `json:"savesSize"`
}

type status struct {
	mu      sync.RWMutex
	now     *statusNow
	watched time.Time // when somebody last looked at the page
	recent  []recentSample
}

// speed is the current speed of the game in percent.
func (s *status) speed() (float64, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.now == nil {
		return 0, false
	}
	v, ok := s.now.Values["speed"]
	return v, ok
}

// procRoot is replaced by the tests.
var procRoot = "/proc"

type cpuTimes struct{ total, idle, wait, steal float64 }

type counters struct {
	at          time.Time
	cpu         []cpuTimes // the whole server first, then each core
	procs       map[int]float64
	read, write float64
	in, out     float64
}

type sampler struct {
	s        *server
	last     *counters
	cgroup   string
	mainPID  int
	since    int64
	dbPID    int
	fixed    statusNow
	slowNext time.Time

	asked          time.Time
	game           figures // the last answer of the game
	rate, expected float64
}

func readLines(path string) []string {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimRight(string(b), "\n"), "\n")
}

func atof(s string) float64 { v, _ := strconv.ParseFloat(s, 64); return v }

func readCPU() (out []cpuTimes, boot int64) {
	for _, l := range readLines(filepath.Join(procRoot, "stat")) {
		f := strings.Fields(l)
		if len(f) > 1 && f[0] == "btime" {
			boot, _ = strconv.ParseInt(f[1], 10, 64)
		}
		if len(f) < 9 || !strings.HasPrefix(f[0], "cpu") {
			continue
		}
		var c cpuTimes
		for i, v := range f[1:9] { // guest times are already part of user and nice
			n := atof(v)
			c.total += n
			switch i {
			case 3:
				c.idle = n
			case 4:
				c.wait = n
			case 7:
				c.steal = n
			}
		}
		out = append(out, c)
	}
	return out, boot
}

func readMemory() map[string]float64 {
	m := map[string]float64{}
	for _, l := range readLines(filepath.Join(procRoot, "meminfo")) {
		if f := strings.Fields(l); len(f) >= 2 {
			m[strings.TrimSuffix(f[0], ":")] = atof(f[1]) * 1024
		}
	}
	return m
}

// physical reports whether a disk or network card is a real one. Partitions, bridges and loop
// devices would count the same bytes twice.
func physical(class, name string) bool {
	_, err := os.Stat(filepath.Join("/sys", class, name, "device"))
	return err == nil
}

func readNetwork() (in, out float64) {
	var allIn, allOut float64
	real := false
	for _, l := range readLines(filepath.Join(procRoot, "net/dev")) {
		name, rest, ok := strings.Cut(l, ":")
		f := strings.Fields(rest)
		if name = strings.TrimSpace(name); !ok || name == "lo" || len(f) < 9 {
			continue
		}
		allIn, allOut = allIn+atof(f[0]), allOut+atof(f[8])
		if physical("class/net", name) {
			real = true
			in, out = in+atof(f[0]), out+atof(f[8])
		}
	}
	if !real {
		return allIn, allOut
	}
	return in, out
}

func readDisks() (read, write float64) {
	for _, l := range readLines(filepath.Join(procRoot, "diskstats")) {
		if f := strings.Fields(l); len(f) >= 10 && physical("block", f[2]) {
			read, write = read+atof(f[5])*512, write+atof(f[9])*512
		}
	}
	return read, write
}

type process struct {
	cpu, memory float64 // seconds used so far, bytes in memory
	threads     int
}

func readProcess(pid int) (process, bool) {
	dir := filepath.Join(procRoot, strconv.Itoa(pid))
	b, err := os.ReadFile(filepath.Join(dir, "stat"))
	if err != nil {
		return process{}, false
	}
	// The name in brackets may contain spaces and brackets.
	f := strings.Fields(string(b[strings.LastIndexByte(string(b), ')')+1:]))
	if len(f) < 22 {
		return process{}, false
	}
	threads, _ := strconv.Atoi(f[17])
	return process{(atof(f[11]) + atof(f[12])) / 100, atof(f[21]) * float64(os.Getpagesize()), threads}, true
}

// findGame asks systemd where the processes of the game are.
func (p *sampler) findGame(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, "systemctl", "show", p.s.cfg.Service, "--timestamp=unix", "-p", "MainPID,ControlGroup,ActiveEnterTimestamp").Output()
	p.cgroup, p.mainPID, p.since = "", 0, 0
	if err != nil {
		return
	}
	for _, l := range strings.Split(string(b), "\n") {
		k, v, _ := strings.Cut(l, "=")
		switch k {
		case "MainPID":
			p.mainPID, _ = strconv.Atoi(v)
		case "ControlGroup":
			p.cgroup = v
		case "ActiveEnterTimestamp":
			p.since, _ = strconv.ParseInt(strings.TrimPrefix(v, "@"), 10, 64)
		}
	}
}

func (p *sampler) gamePIDs(ctx context.Context) []int {
	list := func() (out []int) {
		if p.mainPID == 0 {
			return nil
		}
		if _, ok := readProcess(p.mainPID); !ok {
			return nil
		}
		if p.cgroup != "" {
			for _, l := range readLines(filepath.Join("/sys/fs/cgroup", p.cgroup, "cgroup.procs")) {
				if n, err := strconv.Atoi(l); err == nil && n > 0 {
					out = append(out, n)
				}
			}
		}
		if len(out) == 0 {
			out = []int{p.mainPID}
		}
		return out
	}
	if pids := list(); pids != nil {
		return pids
	}
	p.findGame(ctx)
	return list()
}

func (p *sampler) findDatabase() int {
	is := func(pid int) bool {
		b, _ := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "comm"))
		n := strings.TrimSpace(string(b))
		return n == "mariadbd" || n == "mysqld"
	}
	if p.dbPID != 0 && is(p.dbPID) {
		return p.dbPID
	}
	p.dbPID = 0
	dirs, _ := os.ReadDir(procRoot)
	for _, d := range dirs {
		if n, err := strconv.Atoi(d.Name()); err == nil && is(n) {
			p.dbPID = n
			break
		}
	}
	return p.dbPID
}

var (
	rateLine  = regexp.MustCompile(`^Game loop rate: ([\d.]+)fps +\(expected: ([\d.]+)fps\)`)
	timesLine = regexp.MustCompile(`^ *(.+?) times: ([\d.]+)ms +([\d.]+)ms +([\d.]+)ms`)
	timeNames = map[string]string{
		"Game loop": "tick", "GL station ticks": "t_station", "GL train ticks": "t_train", "GL road vehicle ticks": "t_road",
		"GL ship ticks": "t_ship", "GL aircraft ticks": "t_aircraft", "GL landscape ticks": "t_land",
		"GL link graph delays": "t_link", "AI/GS scripts total": "t_script",
	}
)

// parseFPS reads the answer of the console command fps. The last of the three times is the average
// of about the last 15 seconds.
func parseFPS(lines []string, v figures) (rate, expected float64) {
	for _, l := range lines {
		if m := rateLine.FindStringSubmatch(l); m != nil {
			rate, expected = atof(m[1]), atof(m[2])
			if expected > 0 {
				v["speed"] = rate / expected * 100
			}
		} else if m := timesLine.FindStringSubmatch(l); m != nil && timeNames[m[1]] != "" {
			v[timeNames[m[1]]] = atof(m[4])
		}
	}
	return rate, expected
}

// askGame renews the figures that only the game knows.
func (p *sampler) askGame(ctx context.Context) {
	p.s.status.mu.RLock()
	watched := time.Since(p.s.status.watched) < 3*sampleEvery
	p.s.status.mu.RUnlock()
	if !watched && time.Since(p.asked) < askGameEvery-time.Second {
		return
	}
	p.asked, p.game, p.rate, p.expected = time.Now(), figures{}, 0, 0
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if lines, err := p.s.game.rcon(ctx, "fps"); err == nil {
		p.rate, p.expected = parseFPS(lines, p.game)
	}
}

func share(part, whole float64) float64 {
	if whole <= 0 {
		return 0
	}
	return math.Min(100, math.Max(0, part/whole*100))
}

func (p *sampler) sample(ctx context.Context) *statusNow {
	n := p.fixed
	v := figures{}
	n.Values, n.Cores = v, []float64{}

	if snap := p.s.game.snapshot(); snap.Game.Connected {
		v["players"], v["vehicles"] = float64(len(snap.Clients)), 0
		for _, c := range snap.Companies {
			for _, k := range c.Vehicles {
				v["vehicles"] += float64(k)
			}
		}
		if !snap.Game.Paused {
			p.askGame(ctx)
			for k, x := range p.game {
				v[k] = x
			}
			n.Rate, n.Expected = p.rate, p.expected
		} else {
			p.asked = time.Time{}
		}
	} else {
		p.asked = time.Time{}
	}

	now := &counters{at: time.Now(), procs: map[int]float64{}}
	now.cpu, n.BootTime = readCPU()
	now.in, now.out = readNetwork()
	now.read, now.write = readDisks()

	mem := readMemory()
	n.MemTotal, n.SwapTotal = mem["MemTotal"], mem["SwapTotal"]
	v["mem"], v["swap"] = mem["MemTotal"]-mem["MemAvailable"], mem["SwapTotal"]-mem["SwapFree"]
	if f := strings.Fields(strings.Join(readLines(filepath.Join(procRoot, "loadavg")), " ")); len(f) >= 3 {
		n.Load = [3]float64{atof(f[0]), atof(f[1]), atof(f[2])}
		v["load1"] = n.Load[0]
	}

	groups := map[string][]int{"game": p.gamePIDs(ctx), "app": {os.Getpid()}}
	if pid := p.findDatabase(); pid != 0 {
		groups["db"] = []int{pid}
	}
	n.GameSince = p.since
	used := map[string]float64{}
	for name, pids := range groups {
		for _, pid := range pids {
			q, ok := readProcess(pid)
			if !ok {
				continue
			}
			now.procs[pid] = q.cpu
			v[name+"_mem"] += q.memory
			if name == "game" {
				n.Threads += q.threads
			}
			if p.last != nil {
				if before, ok := p.last.procs[pid]; ok {
					used[name] += math.Max(0, q.cpu-before)
					v[name+"_cpu"] = 0
				}
			}
		}
	}

	if l := p.last; l != nil {
		if secs := now.at.Sub(l.at).Seconds(); secs > 0 {
			for name, u := range used {
				v[name+"_cpu"] = u / secs * 100
			}
			for name, d := range map[string]float64{"disk_read": now.read - l.read, "disk_write": now.write - l.write, "net_in": now.in - l.in, "net_out": now.out - l.out} {
				v[name] = math.Max(0, d/secs)
			}
		}
		if len(l.cpu) == len(now.cpu) {
			for i := range now.cpu {
				a, b := l.cpu[i], now.cpu[i]
				total := b.total - a.total
				busy := share(total-(b.idle-a.idle)-(b.wait-a.wait), total)
				if i > 0 {
					n.Cores = append(n.Cores, busy)
					continue
				}
				v["cpu"], v["cpu_wait"], v["cpu_steal"] = busy, share(b.wait-a.wait, total), share(b.steal-a.steal, total)
			}
		}
	}
	p.last = now

	n.Disks = p.disks()
	for _, d := range n.Disks {
		if d.Path == p.s.cfg.OpenTTDDir || len(n.Disks) == 1 {
			v["disk"] = float64(d.Used)
		}
	}
	if _, ok := v["disk"]; !ok && len(n.Disks) > 0 {
		v["disk"] = float64(n.Disks[0].Used)
	}
	n.Time = now.at
	return &n
}

// disks lists the file systems of the server, the game and the database, each of them once.
func (p *sampler) disks() []fileSystem {
	out, seen := []fileSystem{}, map[uint64]bool{}
	for _, path := range []string{p.s.cfg.OpenTTDDir, "/", "/var/lib/mysql"} {
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		dev := uint64(info.Sys().(*syscall.Stat_t).Dev)
		var f syscall.Statfs_t
		if seen[dev] || syscall.Statfs(path, &f) != nil || f.Blocks == 0 {
			continue
		}
		seen[dev] = true
		size := uint64(f.Bsize)
		out = append(out, fileSystem{path, (f.Blocks - f.Bfree + f.Bavail) * size, (f.Blocks - f.Bfree) * size})
	}
	return out
}

// slow collects what hardly changes and costs more to find out.
func (p *sampler) slow(ctx context.Context) {
	p.slowNext = time.Now().Add(10 * time.Minute)
	f := &p.fixed
	if f.OS == "" {
		for _, l := range readLines("/etc/os-release") {
			if v, ok := strings.CutPrefix(l, "PRETTY_NAME="); ok {
				f.OS = strings.Trim(v, `"`)
			}
		}
		f.Kernel = strings.Join(readLines(filepath.Join(procRoot, "sys/kernel/osrelease")), "")
		if c, err := os.Open(filepath.Join(procRoot, "cpuinfo")); err == nil {
			for s := bufio.NewScanner(c); f.Processor == "" && s.Scan(); {
				if k, v, _ := strings.Cut(s.Text(), ":"); strings.TrimSpace(k) == "model name" {
					f.Processor = strings.TrimSpace(v)
				}
			}
			c.Close()
		}
		if f.Processor == "" {
			f.Processor = runtime.GOARCH
		}
	}
	p.s.db.db.QueryRowContext(ctx, `SELECT VERSION(),COALESCE((SELECT SUM(data_length+index_length) FROM information_schema.tables WHERE table_schema=DATABASE()),0)`).Scan(&f.DBVersion, &f.DBSize)
	f.SavesSize = 0
	filepath.WalkDir(p.s.saveDir(false), func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if i, err := d.Info(); err == nil {
				f.SavesSize += float64(i.Size())
			}
		}
		return nil
	})
}

// minute collects the samples of one minute.
type minute struct {
	start  time.Time
	sum, n figures
	ext    figures
}

func (m *minute) add(v figures) {
	for k, x := range v {
		m.sum[k] += x
		m.n[k]++
		if old, ok := m.ext[k+"_max"]; !ok || x > old {
			m.ext[k+"_max"] = x
		}
		if old, ok := m.ext[k+"_min"]; !ok || x < old {
			m.ext[k+"_min"] = x
		}
	}
}

// row returns the values for the database, nil where nothing was measured.
func (m *minute) row() []any {
	out := []any{}
	for _, c := range statusColumns {
		if x, ok := m.ext[c]; ok {
			out = append(out, x)
		} else if m.n[c] > 0 {
			out = append(out, m.sum[c]/m.n[c])
		} else {
			out = append(out, nil)
		}
	}
	return out
}

func newMinute(t time.Time) *minute {
	return &minute{t.UTC().Truncate(time.Minute), figures{}, figures{}, figures{}}
}

func (s *server) watchStatus(ctx context.Context) {
	p := &sampler{s: s}
	tick := time.NewTicker(sampleEvery)
	defer tick.Stop()
	m := newMinute(time.Now())
	for {
		if time.Now().After(p.slowNext) {
			p.slow(ctx)
		}
		n := p.sample(ctx)
		if ctx.Err() != nil {
			return
		}
		s.status.mu.Lock()
		s.status.now = n
		s.status.remember(n)
		s.status.mu.Unlock()
		if t := n.Time.UTC().Truncate(time.Minute); !t.Equal(m.start) {
			if len(m.n) > 0 {
				if err := s.db.addStatus(m.start, m.row()); err != nil {
					log.Printf("status: %v", err)
				}
			}
			m = newMinute(t)
		}
		m.add(n.Values)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (s *store) addStatus(at time.Time, row []any) error {
	_, err := s.db.Exec(`REPLACE INTO status_history (time,`+strings.Join(statusColumns, ",")+`) VALUES (?`+strings.Repeat(",?", len(row))+`)`, append([]any{at}, row...)...)
	return err
}

type statusHistory struct {
	Step   int                   `json:"step"`
	Time   []int64               `json:"t"`
	Values map[string][]*float64 `json:"values"`
}

func (s *store) statusHistory(hours int) (*statusHistory, error) {
	step := map[int]int{1: 60, 24: 300, 168: 1800, 2160: 21600}[hours]
	if step == 0 {
		hours, step = 24, 300
	}
	q := `SELECT UNIX_TIMESTAMP(time) DIV ? * ?`
	for _, c := range statusColumns {
		switch {
		case strings.HasSuffix(c, "_max"):
			q += ",MAX(" + c + ")"
		case strings.HasSuffix(c, "_min"):
			q += ",MIN(" + c + ")"
		default:
			q += ",AVG(" + c + ")"
		}
	}
	rows, err := s.db.Query(q+` FROM status_history WHERE time>=? GROUP BY 1 ORDER BY 1`, step, step, time.Now().UTC().Add(-time.Duration(hours)*time.Hour))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	h := &statusHistory{Step: step, Time: []int64{}, Values: map[string][]*float64{}}
	for _, c := range statusColumns {
		h.Values[c] = []*float64{}
	}
	for rows.Next() {
		var t int64
		row, to := make([]*float64, len(statusColumns)), []any{&t}
		for i := range row {
			to = append(to, &row[i])
		}
		if err := rows.Scan(to...); err != nil {
			return nil, err
		}
		h.Time = append(h.Time, t)
		for i, c := range statusColumns {
			if row[i] != nil {
				*row[i] = math.Round(*row[i]*1000) / 1000
			}
			h.Values[c] = append(h.Values[c], row[i])
		}
	}
	return h, rows.Err()
}

func (s *server) getStatus(w http.ResponseWriter, _ *http.Request, _ *Admin) {
	s.status.mu.Lock()
	s.status.watched = time.Now()
	n := s.status.now
	s.status.mu.Unlock()
	reply(w, n)
}

func (s *server) getStatusHistory(w http.ResponseWriter, r *http.Request, _ *Admin) {
	hours, _ := strconv.Atoi(r.URL.Query().Get("hours"))
	h, err := s.db.statusHistory(hours)
	if err != nil {
		oops(w, err)
		return
	}
	reply(w, h)
}
