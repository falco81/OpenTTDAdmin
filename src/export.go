package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The export of the page Status: everything needed to find out why a game is slow, in one file
// that can be given to somebody else. Passwords, keys and addresses never get into it.

const (
	exportSlot = "OpenTTDAdmin-export"
	recentMost = 360 // samples kept in memory, an hour
)

var addresses = regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}\b|(?i)\b(?:[0-9a-f]{0,4}:){3,7}[0-9a-f]{0,4}`)
var clockTime = regexp.MustCompile(`^\d\d:\d\d:\d\d(:\d\d)?$`)
var longHex = regexp.MustCompile(`(?i)\b[0-9a-f]{32,}\b`)

// harmless removes what a log should not tell to others.
func harmless(b []byte) []byte {
	b = ownQuestions.ReplaceAll(b, nil)
	b = chatPassword.ReplaceAll(secretArg.ReplaceAll(b, []byte("${1}…")), []byte("${1} …"))
	b = longHex.ReplaceAll(b, []byte("(key)"))
	return addresses.ReplaceAllFunc(b, func(a []byte) []byte {
		if clockTime.Match(a) || bytes.Equal(a, []byte("127.0.0.1")) {
			return a
		}
		return []byte("(address)")
	})
}

const exportGuide = `Performance data of an OpenTTD server, exported by OpenTTDAdmin.

summary.json     versions, the machine, the game and the newest measurement
history.csv      one line per minute, up to 90 days: averages, *_max and *_min are extremes
recent.csv       one line per 10 seconds, the last hour at most
fps.txt          what the game itself says about its speed
companies.csv    vehicles and stations of each company
settings.json    settings of the running game that are numbers or choices
processes.csv    processes with the most processor time, measured for 2 seconds
system/          counters of the Linux kernel
game.log         last lines of the log of the game
app.log          last lines of the log of OpenTTDAdmin
game.sav         the running game, only when it was asked for

speed is in percent of the full speed. tick and t_* are milliseconds per tick, the game slows down when
tick is over about 27. Percentages of processes count one processor core as 100, cpu is the whole server.
Sizes are in bytes, disk_* and net_* in bytes per second. An empty field was not measured.

Passwords, keys and network addresses were left out. The logs contain names of players and their chat, and
the saved game contains names and public keys of players.
`

type exporter struct {
	z    *zip.Writer
	errs []string
}

func (e *exporter) add(name string, write func(io.Writer) error) {
	w, err := e.z.CreateHeader(&zip.FileHeader{Name: "openttd-performance/" + name, Method: zip.Deflate, Modified: time.Now()})
	if err == nil {
		err = write(w)
	}
	e.fail(name, err)
}

func (e *exporter) fail(name string, err error) {
	if err != nil {
		e.errs = append(e.errs, name+": "+err.Error())
	}
}

func (e *exporter) json(name string, v any) {
	e.add(name, func(w io.Writer) error {
		j := json.NewEncoder(w)
		j.SetIndent("", "  ")
		return j.Encode(v)
	})
}

func (e *exporter) csv(name string, rows [][]string) {
	e.add(name, func(w io.Writer) error {
		c := csv.NewWriter(w)
		return c.WriteAll(rows)
	})
}

func number(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

type recentSample struct {
	at     time.Time
	values figures
}

func (s *status) remember(n *statusNow) {
	if len(s.recent) >= recentMost {
		s.recent = slices.Delete(s.recent, 0, len(s.recent)-recentMost+1)
	}
	s.recent = append(s.recent, recentSample{n.Time, n.Values})
}

// rawHistory calls row with every stored minute.
func (s *store) rawHistory(ctx context.Context, row func([]string) error) error {
	rows, err := s.db.QueryContext(ctx, `SELECT UNIX_TIMESTAMP(time),`+strings.Join(statusColumns, ",")+` FROM status_history ORDER BY time`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var t int64
		v, to := make([]*float64, len(statusColumns)), []any{&t}
		for i := range v {
			to = append(to, &v[i])
		}
		if err := rows.Scan(to...); err != nil {
			return err
		}
		out := []string{time.Unix(t, 0).UTC().Format(time.RFC3339)}
		for _, x := range v {
			if x == nil {
				out = append(out, "")
			} else {
				out = append(out, number(*x))
			}
		}
		if err := row(out); err != nil {
			return err
		}
	}
	return rows.Err()
}

func processList() map[int]process {
	out := map[int]process{}
	dirs, _ := os.ReadDir(procRoot)
	for _, d := range dirs {
		if id, err := strconv.Atoi(d.Name()); err == nil {
			if p, ok := readProcess(id); ok {
				out[id] = p
			}
		}
	}
	return out
}

func busiest(ctx context.Context) [][]string {
	const wait = 2 * time.Second
	before, from := processList(), time.Now()
	select {
	case <-ctx.Done():
	case <-time.After(wait):
	}
	after, passed := processList(), time.Since(from).Seconds()
	type item struct {
		name    string
		cpu     float64
		mem     float64
		threads int
	}
	list := []item{}
	for id, p := range after {
		name := strings.Join(readLines(filepath.Join(procRoot, strconv.Itoa(id), "comm")), "")
		old, ok := before[id]
		if !ok || name == "" {
			continue
		}
		list = append(list, item{name, share(p.cpu-old.cpu, passed), p.memory, p.threads})
	}
	slices.SortFunc(list, func(a, b item) int {
		if a.cpu != b.cpu {
			return map[bool]int{true: -1, false: 1}[a.cpu > b.cpu]
		}
		return int(max(-1, min(1, b.mem-a.mem)))
	})
	out := [][]string{{"process", "cpu_percent", "memory", "threads"}}
	for _, p := range list[:min(len(list), 40)] {
		out = append(out, []string{p.name, strconv.FormatFloat(p.cpu, 'f', 1, 64), number(p.mem), strconv.Itoa(p.threads)})
	}
	return out
}

func (s *server) getStatusExport(w http.ResponseWriter, r *http.Request, a *Admin) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	snap := s.game.snapshot()
	save := ""
	if r.URL.Query().Get("save") == "1" {
		p, err := s.saveAs(ctx, exportSlot)
		if err != nil {
			oops(w, err)
			return
		}
		defer os.Remove(p)
		save = p
	}
	s.log(a, "status_export", "")
	name := "openttd-performance-" + time.Now().Format("20060102-150405") + ".zip"
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	e := &exporter{z: zip.NewWriter(w)}
	e.add("README.txt", func(w io.Writer) error { _, err := io.WriteString(w, exportGuide); return err })

	s.status.mu.RLock()
	now, recent := s.status.now, slices.Clone(s.status.recent)
	s.status.mu.RUnlock()
	players := 0
	for _, c := range snap.Clients {
		if !c.Web {
			players++
		}
	}
	g := snap.Game
	e.json("summary.json", map[string]any{"made": time.Now().UTC(), "app": version, "now": now, "game": map[string]any{
		"connected": g.Connected, "version": g.Version, "mapX": g.MapX, "mapY": g.MapY, "climate": g.Climate, "date": g.Date, "paused": g.Paused, "script": g.Script,
		"companies": len(snap.Companies), "players": players, "webPlayers": len(snap.Clients) - players}})
	e.add("history.csv", func(w io.Writer) error {
		c := csv.NewWriter(w)
		c.Write(append([]string{"time"}, statusColumns...))
		if err := s.db.rawHistory(ctx, c.Write); err != nil {
			return err
		}
		c.Flush()
		return c.Error()
	})
	names := []string{}
	for _, x := range recent {
		for k := range x.values {
			if !slices.Contains(names, k) {
				names = append(names, k)
			}
		}
	}
	slices.Sort(names)
	rows := [][]string{append([]string{"time"}, names...)}
	for _, x := range recent {
		row := []string{x.at.UTC().Format(time.RFC3339)}
		for _, k := range names {
			if v, ok := x.values[k]; ok {
				row = append(row, number(v))
			} else {
				row = append(row, "")
			}
		}
		rows = append(rows, row)
	}
	e.csv("recent.csv", rows)

	rows = [][]string{{"company", "trains", "road_vehicles_goods", "road_vehicles_passengers", "aircraft", "ships", "stations_train", "stations_goods", "stations_bus", "airports", "harbours"}}
	for _, c := range snap.Companies {
		row := []string{strconv.Itoa(c.ID)}
		for _, v := range c.Vehicles {
			row = append(row, strconv.Itoa(int(v)))
		}
		for _, v := range c.Stations {
			row = append(row, strconv.Itoa(int(v)))
		}
		rows = append(rows, row)
	}
	e.csv("companies.csv", rows)
	if g.Connected {
		out, err := s.game.rcon(ctx, "fps")
		e.fail("fps.txt", err)
		e.add("fps.txt", func(w io.Writer) error { _, err := io.WriteString(w, strings.Join(out, "\n")+"\n"); return err })
		cur, err := s.currentSettings(ctx)
		e.fail("settings.json", err)
		safe := map[string]string{}
		for k, v := range cur {
			// Texts may name people, places or passwords.
			if m, ok := s.meta[k]; ok && !secret(k) && (m.Type == "bool" || m.Type == "int" || m.Type == "enum") {
				safe[k] = v
			}
		}
		e.json("settings.json", safe)
	}
	e.csv("processes.csv", busiest(ctx))
	for _, f := range []string{"loadavg", "meminfo", "stat", "vmstat", "diskstats", "cpuinfo", "pressure/cpu", "pressure/io", "pressure/memory"} {
		if b, err := os.ReadFile(filepath.Join(procRoot, f)); err == nil { // some kernels have no pressure
			e.add("system/"+strings.ReplaceAll(f, "/", "-")+".txt", func(w io.Writer) error { _, err := w.Write(b); return err })
		}
	}
	for _, l := range [][2]string{{"game.log", s.cfg.Service}, {"app.log", "openttdadmin"}} {
		b, err := exec.CommandContext(ctx, "journalctl", "-u", l[1], "-n", "4000", "--no-pager", "-o", "short-iso").Output()
		e.fail(l[0], err)
		e.add(l[0], func(w io.Writer) error { _, err := w.Write(harmless(b)); return err })
	}
	if save != "" {
		e.add("game.sav", func(w io.Writer) error {
			f, err := os.Open(save)
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = io.Copy(w, f)
			return err
		})
	}
	if len(e.errs) > 0 {
		log.Printf("export: %s", strings.Join(e.errs, "; "))
		e.add("errors.txt", func(w io.Writer) error { _, err := fmt.Fprintln(w, strings.Join(e.errs, "\n")); return err })
	}
	if err := e.z.Close(); err != nil {
		log.Printf("export: %v", err)
	}
}
