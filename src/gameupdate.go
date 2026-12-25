package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Upgrades of the OpenTTD server.
//
// The web service asks systemd to start openttdadmin-game-update@VERSION.service, which runs
// "openttdadmin game-update VERSION" as the user of the game server, not as root. The order is:
// download, check, backup, stop the game, replace the files, start it and check that the same game
// goes on. Nothing is touched before the backup is complete, and any failure after that brings the
// previous version back.

const (
	gameReleases    = "https://cdn.openttd.org/openttd-releases"
	gameUpdateState = "/var/lib/OpenTTDAdmin/game/update.json"
	clientVersion   = "16.0" // of the live game and the map renderer in this package
	keepBackups     = 3
	noticeTime      = 20 * time.Second
)

// The working directory is inside the OpenTTD directory, so that files can be moved by renaming.
func gameWorkDir(cfg *Config) string { return filepath.Join(cfg.OpenTTDDir, ".OpenTTDAdmin-upgrade") }
func backupDir(cfg *Config) string   { return filepath.Join(cfg.OpenTTDDir, "backup") }

var gameVersionForm = regexp.MustCompile(`^(0|[1-9]\d{0,3})\.(\d{1,3})(?:\.(\d{1,3}))?$`)

// newerGame reports whether the OpenTTD version a is higher than b. Both must be stable releases.
func newerGame(a, b string) bool {
	x, y := gameVersionForm.FindStringSubmatch(a), gameVersionForm.FindStringSubmatch(b)
	if x == nil || y == nil {
		return false
	}
	for i := 1; i < 4; i++ {
		n, _ := strconv.Atoi(x[i])
		m, _ := strconv.Atoi(y[i])
		if n != m {
			return n > m
		}
	}
	return false
}

// GameRelease is a stable release of OpenTTD for this kind of computer.
type GameRelease struct {
	Version string `json:"version"`
	Date    string `json:"date"`
	Size    int64  `json:"size"`
	Notes   string `json:"notes"`
	SHA256  string `json:"-"`
	File    string `json:"-"`
}

// yamlItems reads the simple lists of the download server: top-level values and the "- key: value"
// items below them.
func yamlItems(text string) (top map[string]string, items []map[string]string) {
	top = map[string]string{}
	for _, l := range strings.Split(text, "\n") {
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		switch {
		case strings.HasPrefix(k, "- "):
			items = append(items, map[string]string{k[2:]: v})
		case strings.HasPrefix(k, "  ") && len(items) > 0:
			items[len(items)-1][strings.TrimSpace(k)] = v
		default:
			top[k] = v
		}
	}
	return top, items
}

func fetchText(ctx context.Context, addr string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var b bytes.Buffer
	err := fetch(ctx, addr, 8<<20, &b)
	return b.String(), err
}

// latestGame returns the newest stable release.
func latestGame(ctx context.Context) (*GameRelease, error) {
	text, err := fetchText(ctx, gameReleases+"/latest.yaml")
	if err != nil {
		return nil, err
	}
	_, items := yamlItems(text)
	for _, i := range items {
		if i["name"] == "stable" && i["category"] == "openttd" && gameVersionForm.MatchString(i["version"]) {
			return gameRelease(ctx, i["version"])
		}
	}
	return nil, updateFail("gup_index", nil)
}

func gameRelease(ctx context.Context, v string) (*GameRelease, error) {
	text, err := fetchText(ctx, gameReleases+"/"+v+"/manifest.yaml")
	if err != nil {
		return nil, err
	}
	r, err := parseManifest(text, v)
	if err != nil {
		return nil, err
	}
	if text, err := fetchText(ctx, gameReleases+"/"+v+"/changelog.md"); err == nil {
		r.Notes = changesOf(text, v)
	}
	return r, nil
}

func parseManifest(text, v string) (*GameRelease, error) {
	top, items := yamlItems(text)
	if top["name"] != "stable" || top["version"] != v {
		return nil, updateFail("gup_index", nil)
	}
	name := "openttd-" + v + "-linux-generic-amd64.tar.xz"
	for _, i := range items {
		size, _ := strconv.ParseInt(i["size"], 10, 64)
		if i["id"] == name && size > 0 && size <= maxPackage && len(i["sha256sum"]) == 64 {
			day, _, _ := strings.Cut(top["date"], "T")
			return &GameRelease{Version: v, Date: day, Size: size, SHA256: i["sha256sum"], File: name}, nil
		}
	}
	return nil, updateFail("gup_index", nil)
}

// changesOf cuts the part about one version out of the changelog.
func changesOf(text, v string) string {
	_, rest, ok := strings.Cut(text, "\n### "+v+" (")
	if !ok {
		return ""
	}
	_, rest, _ = strings.Cut(rest, "\n")
	if i := strings.Index(rest, "\n##"); i >= 0 {
		rest = rest[:i]
	}
	if rest = strings.TrimSpace(rest); len(rest) > 20000 {
		rest = strings.ToValidUTF8(rest[:20000], "") + "…"
	}
	return rest
}

var helpVersion = regexp.MustCompile(`(?m)^OpenTTD (\S+)$`) // messages about scripts may come first

// programVersion asks an OpenTTD program for its version.
func programVersion(ctx context.Context, program string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, "-h")
	cmd.Dir = filepath.Dir(program)
	cmd.Env = append(os.Environ(), "HOME="+os.TempDir()) // it may create its directories there
	b, err := cmd.CombinedOutput()
	if m := helpVersion.FindSubmatch(b); m != nil && err == nil {
		return string(m[1]), nil
	}
	if err == nil {
		err = errors.New("unexpected answer")
	}
	return "", fmt.Errorf("%w: %s", err, bytes.TrimSpace(b[:min(len(b), 500)]))
}

// installedGame remembers the version until the program changes.
type installedGame struct {
	mu      sync.Mutex
	version string
	changed time.Time
}

func (g *installedGame) get(ctx context.Context, cfg *Config) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	p := filepath.Join(cfg.OpenTTDDir, "openttd")
	fi, err := os.Stat(p)
	if err != nil {
		return ""
	}
	if g.version == "" || !fi.ModTime().Equal(g.changed) {
		// The answer is kept, so it must not depend on the patience of one browser.
		if g.version, err = programVersion(context.WithoutCancel(ctx), p); err != nil {
			log.Printf("version of OpenTTD: %v", err)
		}
		g.changed = fi.ModTime()
	}
	return g.version
}

// lockGame makes sure that only one process works on the files of the game.
func lockGame(cfg *Config) (func(), bool) {
	f, err := os.OpenFile(gameWorkDir(cfg)+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, false
	}
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		f.Close()
		return nil, false
	}
	return func() { f.Close() }, true
}

// swap replaces files by renaming and keeps the old ones. Its journal is on the disk before the
// first file moves, so that an interrupted swap can be undone after a restart.
type swap struct {
	dir, work string
	Files     []string `json:"files"` // relative paths of the new files
	Ready     bool     `json:"ready"` // all files are in place
}

func (s *swap) journal() string { return filepath.Join(s.work, "journal.json") }

func (s *swap) write() error {
	b, _ := json.Marshal(s)
	f, err := os.Create(s.journal() + ".new")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if e := f.Sync(); err == nil {
		err = e
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(s.journal()+".new", s.journal())
	}
	return err
}

func readSwap(dir, work string) *swap {
	s := &swap{dir: dir, work: work}
	b, err := os.ReadFile(s.journal())
	if err != nil || json.Unmarshal(b, s) != nil {
		return nil
	}
	return s
}

func (s *swap) run() error {
	if err := s.write(); err != nil {
		return err
	}
	for _, f := range s.Files {
		old, now := filepath.Join(s.work, "old", f), filepath.Join(s.dir, f)
		if err := os.MkdirAll(filepath.Dir(old), 0700); err != nil {
			return err
		}
		if err := makeDirs(filepath.Dir(now)); err != nil {
			return err
		}
		if fi, err := os.Lstat(now); err == nil {
			if fi.IsDir() {
				return fmt.Errorf("%s is a directory", now)
			}
			if err := os.Rename(now, old); err != nil {
				return err
			}
		}
		if err := os.Rename(filepath.Join(s.work, "new", f), now); err != nil {
			return err
		}
	}
	s.Ready = true
	return s.write()
}

// makeDirs creates missing directories readable for everyone, whatever the umask is.
func makeDirs(dir string) error {
	if _, err := os.Stat(dir); err == nil {
		return nil
	}
	if err := makeDirs(filepath.Dir(dir)); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0755); err != nil {
		return err
	}
	return os.Chmod(dir, 0755)
}

// undo puts every old file back. It can run any number of times and after any part of run.
func (s *swap) undo() error {
	var first error
	there := func(p string) bool { _, err := os.Lstat(p); return err == nil }
	for _, f := range s.Files {
		now, old := filepath.Join(s.dir, f), filepath.Join(s.work, "old", f)
		fresh, undone := filepath.Join(s.work, "new", f), filepath.Join(s.work, "undone", f)
		var err error
		if !there(fresh) && !there(undone) && there(now) { // the new file is in place
			if err = os.MkdirAll(filepath.Dir(undone), 0700); err == nil {
				err = os.Rename(now, undone)
			}
		}
		if err == nil && there(old) {
			err = os.Rename(old, now)
		}
		if err != nil && first == nil {
			first = err
		}
	}
	return first
}

// gameUpgrade is one run of the command game-update.
type gameUpgrade struct {
	cfg     *Config
	job     *updateJob
	rel     *GameRelease
	game    *Game
	srv     *server // only for its functions that save and load games
	swap    *swap
	before  GameInfo // the game that has to go on
	stopped time.Time
	mods    []gameMod // that the game had before
	start   string    // the save to go on with, when it is not the one made for an upgrade
}

func (u *gameUpgrade) saveName() string { return "before-openttd-" + u.job.Version }
func (u *gameUpgrade) save() string {
	if u.start != "" {
		return u.start
	}
	return filepath.Join(u.srv.saveDir(false), u.saveName()+".sav")
}

// runGameUpdate is the command "game-update VERSION". It runs as the user of the game server.
func runGameUpdate(ctx context.Context, cfg *Config, db *store, v string) error {
	if os.Getuid() == 0 {
		return errors.New("run this as the user of the game server, not as root")
	}
	if !gameVersionForm.MatchString(v) {
		return errors.New("usage: openttdadmin game-update VERSION")
	}
	// Links are resolved once, so that all renames stay on the same file system.
	if real, err := filepath.EvalSymlinks(cfg.OpenTTDDir); err == nil {
		cfg.OpenTTDDir = real
	}
	unlock, ok := lockGame(cfg)
	if !ok {
		return errors.New("another upgrade is running")
	}
	defer unlock()
	from, _ := programVersion(ctx, filepath.Join(cfg.OpenTTDDir, "openttd"))
	j := &updateJob{Version: v, From: from, path: gameUpdateState}
	if err := doGameUpdate(ctx, cfg, db, j); err != nil {
		var e *updateError
		if !errors.As(err, &e) {
			e = &updateError{"internal", err.Error()}
		}
		j.Error, j.Detail = e.code, e.detail
		j.set("failed")
		return err
	}
	j.set("done")
	return nil
}

func doGameUpdate(ctx context.Context, cfg *Config, db *store, j *updateJob) error {
	j.set("download")
	if readSwap(cfg.OpenTTDDir, gameWorkDir(cfg)) != nil {
		if err := recoverSwap(cfg); err != nil {
			return updateFail("gup_leftover", err)
		}
	}
	fresh := gameMissing(cfg)
	if !fresh && !newerGame(j.Version, j.From) {
		return updateFail("update_version", nil)
	}
	rel, err := gameRelease(ctx, j.Version)
	if err != nil {
		return err
	}
	hubCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	hub := newHub()
	u := &gameUpgrade{cfg: cfg, job: j, rel: rel, game: newGame(cfg.AdminAddr, cfg.adminPassword, hub)}
	u.srv = &server{cfg: cfg, db: db, game: u.game, hub: hub}
	go u.game.run(hubCtx)

	work := gameWorkDir(cfg)
	if err := os.RemoveAll(work); err != nil {
		return updateFail("gup_rights", err)
	}
	if err := os.Mkdir(work, 0700); err != nil {
		return updateFail("gup_rights", err)
	}
	defer func() {
		if readSwap(cfg.OpenTTDDir, work) == nil {
			os.RemoveAll(work)
		}
	}()
	if fresh {
		return u.doInstall(ctx)
	}
	if err := u.prepare(ctx); err != nil {
		return err
	}
	j.set("backup")
	if err := u.backup(ctx); err != nil {
		return err
	}
	// From here on a stop of this program must not leave the game half replaced.
	return u.install(context.WithoutCancel(ctx))
}

// prepare downloads the new version, checks it and tries it out, without touching the old one.
func (u *gameUpgrade) prepare(ctx context.Context) error {
	work := gameWorkDir(u.cfg)
	var st syscall.Statfs_t
	// Packed and unpacked program, the old program in the backup and a few saved games.
	if err := syscall.Statfs(work, &st); err == nil && st.Bavail*uint64(st.Bsize) < uint64(u.rel.Size)*10+(200<<20) {
		return updateFail("gup_space", nil)
	}
	pkg := filepath.Join(work, "package.tar.xz")
	f, err := os.Create(pkg)
	if err != nil {
		return err
	}
	defer f.Close()
	c, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	sum := sha256.New()
	if err := fetch(c, gameReleases+"/"+u.rel.Version+"/"+u.rel.File, u.rel.Size, io.MultiWriter(f, sum)); err != nil {
		return err
	}
	u.job.set("verify")
	if fi, err := f.Stat(); err != nil || fi.Size() != u.rel.Size || hex.EncodeToString(sum.Sum(nil)) != u.rel.SHA256 {
		return updateFail("update_damaged", err)
	}
	fresh := filepath.Join(work, "new")
	files, err := unpackGame(ctx, pkg, strings.TrimSuffix(u.rel.File, ".tar.xz"), fresh)
	if err != nil {
		return updateFail("update_damaged", err)
	}
	os.Remove(pkg)
	if !slices.Contains(files, "openttd") {
		return updateFail("update_damaged", errors.New("the program is missing"))
	}
	if v, err := programVersion(ctx, filepath.Join(fresh, "openttd")); err != nil || v != u.rel.Version {
		return updateFail("gup_program", err)
	}
	u.swap = &swap{dir: u.cfg.OpenTTDDir, work: work, Files: files}
	return writable(u.cfg.OpenTTDDir, files)
}

// writable checks beforehand that all files can be replaced.
func writable(dir string, files []string) error {
	seen := map[string]bool{}
	for _, f := range files {
		d := filepath.Join(dir, filepath.Dir(f))
		for {
			if _, err := os.Stat(d); err == nil || d == dir {
				break
			}
			d = filepath.Dir(d)
		}
		if seen[d] {
			continue
		}
		seen[d] = true
		if syscall.Access(d, 2) != nil { // W_OK
			return updateFail("gup_rights", errors.New(d))
		}
		var a, b syscall.Stat_t
		if syscall.Stat(dir, &a) == nil && syscall.Stat(d, &b) == nil && a.Dev != b.Dev {
			return updateFail("gup_rights", fmt.Errorf("%s is on another file system", d))
		}
	}
	return nil
}

// unpackGame extracts the program without desktop files. Links may only point to their own directory.
func unpackGame(ctx context.Context, pkg, top, to string) ([]string, error) {
	cmd := exec.CommandContext(ctx, "xz", "-dc", pkg)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	files, err := untarGame(out, top, to)
	if err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		return nil, err
	}
	return files, cmd.Wait()
}

func untarGame(in io.Reader, top, to string) ([]string, error) {
	var files []string
	t, left := tar.NewReader(in), int64(maxUnpacked)
	for {
		h, err := t.Next()
		if err == io.EOF {
			_, err = io.Copy(io.Discard, in)
			return files, err
		}
		if err != nil {
			return nil, err
		}
		p := filepath.Clean(h.Name)
		if p == top && h.Typeflag == tar.TypeDir {
			continue
		}
		rel, ok := strings.CutPrefix(p, top+"/")
		if !ok || !filepath.IsLocal(rel) {
			return nil, fmt.Errorf("unexpected path %q", h.Name)
		}
		first, _, _ := strings.Cut(rel, "/")
		if first == "share" || h.Typeflag == tar.TypeDir {
			continue
		}
		// Never replace what belongs to the server and not to the program.
		if first == "save" || first == "backup" || strings.HasPrefix(first, ".") || strings.HasSuffix(rel, ".cfg") {
			return nil, fmt.Errorf("unexpected file %q", h.Name)
		}
		p = filepath.Join(to, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			return nil, err
		}
		switch h.Typeflag {
		case tar.TypeReg:
			if left -= h.Size; left < 0 {
				return nil, errors.New("the package is too large")
			}
			f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return nil, err
			}
			_, err = io.Copy(f, t)
			if e := f.Chmod(0644 | fs.FileMode(h.Mode)&0111); err == nil {
				err = e
			}
			if e := f.Close(); err == nil {
				err = e
			}
			if err != nil {
				return nil, err
			}
		case tar.TypeSymlink:
			if h.Linkname == "" || h.Linkname == ".." || h.Linkname != filepath.Base(h.Linkname) {
				return nil, fmt.Errorf("unexpected link %q", h.Name)
			}
			if err := os.Symlink(h.Linkname, p); err != nil {
				return nil, err
			}
		default:
			return nil, fmt.Errorf("unexpected kind of file %q", h.Name)
		}
		files = append(files, rel)
	}
}

// waitGame waits until the admin port answers after more than the given number of connections.
func (u *gameUpgrade) waitGame(ctx context.Context, loads int, limit time.Duration) (GameInfo, error) {
	end := time.Now().Add(limit)
	for time.Now().Before(end) {
		if i := u.game.snapshot().Game; i.Connected && i.Loads > loads && i.Date != "" {
			return i, nil
		}
		select {
		case <-ctx.Done():
			return GameInfo{}, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	return GameInfo{}, errors.New(u.game.snapshot().Game.Error)
}

// backup saves the running game, lets the new version check it and stores it with the configuration
// and the current program. The upgrade goes on only when all of it has succeeded.
func (u *gameUpgrade) backup(ctx context.Context) error {
	now, err := u.waitGame(ctx, 0, 30*time.Second)
	if err != nil {
		return updateFail("gup_offline", err)
	}
	if now.Version != u.job.From {
		return updateFail("gup_other", fmt.Errorf("%s, %s", now.Version, u.job.From))
	}
	if err := u.keepGame(ctx); err != nil {
		return updateFail("gup_backup", err)
	}
	c, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(c, filepath.Join(gameWorkDir(u.cfg), "new", "openttd"), "-X", "-c", filepath.Join(gameWorkDir(u.cfg), "check.cfg"), "-q", u.save())
	cmd.Dir = u.cfg.OpenTTDDir
	cmd.Env = append(os.Environ(), "HOME="+os.TempDir())
	if b, err := cmd.CombinedOutput(); err != nil {
		return updateFail("gup_save", fmt.Errorf("%w: %s", err, bytes.TrimSpace(b[:min(len(b), 1000)])))
	}
	if _, err := backupGame(u.cfg, u.job.From, append([]string{"save/" + u.saveName() + ".sav"}, u.swap.Files...)); err != nil {
		return updateFail("gup_backup", err)
	}
	return u.backupEverywhere(ctx)
}

// backupEverywhere makes a regular backup too, when there are places for it. The upgrade goes on
// only when it has reached all of them.
func (u *gameUpgrade) backupEverywhere(ctx context.Context) error {
	all, err := u.srv.db.targets()
	if err != nil {
		return updateFail("gup_backup", err)
	}
	if !slices.ContainsFunc(all, func(t *target) bool { return t.Enabled }) {
		return nil
	}
	b := &backups{srv: u.srv, dir: backupState}
	free, err := b.lock()
	if err != nil {
		return err
	}
	defer free()
	r, err := b.run(ctx, "OpenTTD "+u.job.Version, false, nil)
	if err == nil {
		return nil
	}
	why := []string{}
	if r.Error != "" {
		why = append(why, r.Error+" "+r.Detail)
	}
	for _, t := range r.Targets {
		if t.Error != "" {
			why = append(why, t.Name+": "+t.Error+" "+t.Detail)
		}
	}
	return updateFail("gup_backup_sent", errors.New(strings.Join(why, "; ")))
}

// keepGame saves the running game and remembers which one it was.
func (u *gameUpgrade) keepGame(ctx context.Context) error {
	i := u.game.snapshot().Game
	if _, err := u.srv.saveAs(ctx, u.saveName()); err != nil {
		return err
	}
	u.before = i
	return nil
}

// backupGame writes a compressed archive with the configuration and the given files into the
// directory backup, reads it back completely and removes the oldest ones.
func backupGame(cfg *Config, v string, files []string) (string, error) {
	dir := backupDir(cfg)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	entries, err := os.ReadDir(cfg.OpenTTDDir)
	if err != nil {
		return "", err
	}
	list := []string{}
	for _, e := range entries {
		if n := e.Name(); e.Type().IsRegular() && (strings.HasSuffix(n, ".cfg") || strings.HasSuffix(n, ".sh")) {
			list = append(list, n)
		}
	}
	for _, f := range files {
		if _, err := os.Lstat(filepath.Join(cfg.OpenTTDDir, f)); err == nil {
			list = append(list, f)
		}
	}
	name := filepath.Join(dir, "openttd-"+v+"-"+time.Now().Format("20060102-150405")+".tar.gz")
	defer os.Remove(name + ".part")
	want, err := writeArchive(name+".part", cfg.OpenTTDDir, list)
	if err != nil {
		return "", err
	}
	if err := checkArchive(name+".part", want); err != nil {
		return "", err
	}
	if err := os.Rename(name+".part", name); err != nil {
		return "", err
	}
	log.Printf("backup: %s, %d files", name, len(want))
	old, _ := filepath.Glob(filepath.Join(dir, "openttd-*-[0-9]*-[0-9]*.tar.gz"))
	sort.Slice(old, func(i, j int) bool { return modTime(old[i]).After(modTime(old[j])) })
	for _, p := range old[min(len(old), keepBackups):] {
		os.Remove(p)
	}
	return name, nil
}

func modTime(p string) time.Time {
	if fi, err := os.Lstat(p); err == nil {
		return fi.ModTime()
	}
	return time.Time{}
}

// writeArchive returns the checksum of each file it has stored.
func writeArchive(to, dir string, files []string) (map[string]string, error) {
	f, err := os.OpenFile(to, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	z, _ := gzip.NewWriterLevel(f, gzip.BestSpeed)
	t := tar.NewWriter(z)
	sums := map[string]string{}
	add := func(name string) error {
		p := filepath.Join(dir, name)
		fi, err := os.Lstat(p)
		if err != nil {
			return err
		}
		link := ""
		if fi.Mode()&os.ModeSymlink != 0 {
			if link, err = os.Readlink(p); err != nil {
				return err
			}
		} else if !fi.Mode().IsRegular() {
			return fmt.Errorf("%s is not a file", name)
		}
		h, err := tar.FileInfoHeader(fi, link)
		if err != nil {
			return err
		}
		h.Name = name
		if err := t.WriteHeader(h); err != nil {
			return err
		}
		sum := sha256.New()
		if link == "" {
			in, err := os.Open(p)
			if err != nil {
				return err
			}
			defer in.Close()
			if _, err := io.CopyN(io.MultiWriter(t, sum), in, h.Size); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
		}
		sums[name] = link + hex.EncodeToString(sum.Sum(nil))
		return nil
	}
	for _, n := range files {
		if _, ok := sums[n]; ok {
			continue
		}
		if err := add(n); err != nil {
			return nil, err
		}
	}
	for _, end := range []func() error{t.Close, z.Close, f.Sync} {
		if err := end(); err != nil {
			return nil, err
		}
	}
	return sums, nil
}

func checkArchive(p string, want map[string]string) error {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	z, err := gzip.NewReader(bufio.NewReader(f))
	if err != nil {
		return err
	}
	n := 0
	for t := tar.NewReader(z); ; n++ {
		h, err := t.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		sum := sha256.New()
		if _, err := io.Copy(sum, t); err != nil {
			return err
		}
		if want[h.Name] != h.Linkname+hex.EncodeToString(sum.Sum(nil)) {
			return fmt.Errorf("the backup of %s is damaged", h.Name)
		}
	}
	if n != len(want) {
		return errors.New("the backup is incomplete")
	}
	return nil
}

func gameService(ctx context.Context, cfg *Config, verb string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	b, err := exec.CommandContext(ctx, "systemctl", "--no-ask-password", verb, cfg.Service).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl %s %s: %w: %s", verb, cfg.Service, err, bytes.TrimSpace(b))
	}
	return nil
}

// sameGame reports whether b is the game a at the same or a later time.
func sameGame(a, b GameInfo) bool {
	return a.Seed == b.Seed && a.MapX == b.MapX && a.MapY == b.MapY && a.Climate == b.Climate &&
		(len(b.Date) > len(a.Date) || len(b.Date) == len(a.Date) && b.Date >= a.Date)
}

func (u *gameUpgrade) install(ctx context.Context) error {
	u.job.set("install")
	u.game.rcon(ctx, "say "+quote(fmt.Sprintf("The server restarts in %d seconds and will run OpenTTD %s. You need the same version to come back. The game goes on where it stopped.", int(noticeTime.Seconds()), u.job.Version)))
	time.Sleep(noticeTime)
	// The backup is some seconds old by now. This second save loses nothing at all.
	if err := u.keepGame(ctx); err != nil {
		return updateFail("gup_backup", err)
	}
	config, err := u.keepConfig()
	if err == nil {
		u.mods, err = activeMods(ctx, u.cfg.GameAddr)
	}
	if err != nil {
		return updateFail("gup_backup", err)
	}
	loads := u.game.snapshot().Game.Loads
	if err := gameService(ctx, u.cfg, "stop"); err != nil {
		gameService(ctx, u.cfg, "start")
		return updateFail("gup_stop", err)
	}
	u.stopped = time.Now()
	err = u.swap.run()
	if err == nil {
		u.job.set("restart")
		err = u.goOn(ctx, loads, u.job.Version)
	}
	if err != nil {
		return u.goBack(ctx, config, err)
	}
	return os.RemoveAll(u.swap.work)
}

// goOn starts the game server and makes sure that it runs the wanted version and the same game.
func (u *gameUpgrade) goOn(ctx context.Context, loads int, v string) error {
	if err := gameService(ctx, u.cfg, "start"); err != nil {
		return err
	}
	watch, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	go u.watchService(watch, cancel)
	i, err := u.waitGame(watch, loads, 5*time.Minute)
	if e := context.Cause(watch); e != nil {
		return e
	}
	if err != nil {
		return err
	}
	if i.Version != v {
		return fmt.Errorf("the service runs OpenTTD %s instead of %s", i.Version, v)
	}
	if !sameGame(u.before, i) {
		// The admin port answers before the saved game is loaded.
		if n, err := u.waitSame(30 * time.Second); err == nil {
			i = n
		}
	}
	if !sameGame(u.before, i) {
		// The service started another game, such as an older save or a new map.
		log.Printf("the service started another game (%s), loading the saved one (%s)", i.Date, u.before.Date)
		if err := u.loadSaved(ctx); err != nil {
			return err
		}
		if i, err = u.waitSame(3 * time.Minute); err != nil {
			return err
		}
	}
	time.Sleep(5 * time.Second)
	if n := u.game.snapshot().Game; !n.Connected {
		return errors.New("the game server ended shortly after its start: " + n.Error)
	}
	if len(u.mods) > 0 {
		now, err := activeMods(ctx, u.cfg.GameAddr)
		if err != nil {
			return err
		}
		if !slices.EqualFunc(u.mods, now, func(a, b gameMod) bool { return a.key() == b.key() }) {
			return errors.New("the game lost some of its mods")
		}
	}
	log.Printf("the game goes on with OpenTTD %s at %s", v, i.Date)
	return nil
}

func (u *gameUpgrade) loadSaved(ctx context.Context) error {
	if err := copyFile(u.save(), filepath.Join(u.srv.saveDir(false), loadSlot+".sav")); err != nil {
		return err
	}
	return u.srv.loadFromSlot(ctx)
}

// watchService ends the waiting early when the game server keeps falling over.
func (u *gameUpgrade) watchService(ctx context.Context, cancel context.CancelCauseFunc) {
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
		b, _ := exec.CommandContext(ctx, "systemctl", "show", u.cfg.Service, "-p", "ActiveState,NRestarts").Output()
		state, restarts := "", 0
		for _, l := range strings.Split(string(b), "\n") {
			if v, ok := strings.CutPrefix(l, "ActiveState="); ok {
				state = v
			} else if v, ok := strings.CutPrefix(l, "NRestarts="); ok {
				restarts, _ = strconv.Atoi(v)
			}
		}
		if state == "failed" || state == "inactive" || restarts >= 2 {
			cancel(errors.New("the game server ends right after its start"))
			return
		}
	}
}

func (u *gameUpgrade) waitSame(limit time.Duration) (GameInfo, error) {
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(500 * time.Millisecond) {
		if i := u.game.snapshot().Game; i.Connected && sameGame(u.before, i) {
			return i, nil
		}
	}
	return GameInfo{}, errors.New("the saved game could not be loaded")
}

// keepConfig copies the configuration, because a new version may rewrite it in its own way.
func (u *gameUpgrade) keepConfig() ([]string, error) {
	list, err := filepath.Glob(filepath.Join(u.cfg.OpenTTDDir, "*.cfg"))
	if err != nil {
		return nil, err
	}
	to := filepath.Join(u.swap.work, "config")
	if err := os.MkdirAll(to, 0700); err != nil {
		return nil, err
	}
	names := []string{}
	for _, p := range list {
		n := filepath.Base(p)
		if err := copyFile(p, filepath.Join(to, n)); err != nil {
			return nil, err
		}
		if fi, err := os.Stat(p); err == nil {
			os.Chmod(filepath.Join(to, n), fi.Mode().Perm())
		}
		names = append(names, n)
	}
	return names, nil
}

// goBack returns to the previous version and the previous game.
func (u *gameUpgrade) goBack(ctx context.Context, config []string, cause error) error {
	log.Printf("upgrade failed, returning to OpenTTD %s: %v", u.job.From, cause)
	tail, _ := exec.CommandContext(ctx, "journalctl", "-u", u.cfg.Service, "-n", "15", "--no-pager", "-o", "cat").Output()
	detail := strings.TrimSpace(cause.Error() + "\n\n" + strings.ToValidUTF8(string(ownQuestions.ReplaceAll(tail, nil)), ""))
	loads := u.game.snapshot().Game.Loads
	err := gameService(ctx, u.cfg, "stop")
	if e := u.swap.undo(); err == nil {
		err = e
	}
	for _, n := range config {
		if e := copyBack(filepath.Join(u.swap.work, "config", n), filepath.Join(u.cfg.OpenTTDDir, n)); err == nil {
			err = e
		}
	}
	// The previous version cannot read saves of the new one, so they must not be found at the start.
	u.setAside()
	if err == nil {
		err = u.goOn(ctx, loads, u.job.From)
	}
	if err != nil {
		return &updateError{"gup_broken", err.Error() + "\n\n" + detail}
	}
	os.RemoveAll(u.swap.work)
	return &updateError{"gup_start", detail}
}

func copyBack(from, to string) error {
	if err := copyFile(from, to); err != nil {
		return err
	}
	fi, err := os.Stat(from)
	if err != nil {
		return err
	}
	return os.Chmod(to, fi.Mode().Perm())
}

func (u *gameUpgrade) setAside() {
	to := filepath.Join(backupDir(u.cfg), "saves-of-failed-"+u.job.Version+"-"+time.Now().Format("20060102-150405"))
	for _, auto := range []bool{false, true} {
		list, _ := filepath.Glob(filepath.Join(u.srv.saveDir(auto), "*.sav"))
		for _, p := range list {
			if modTime(p).Before(u.stopped) {
				continue
			}
			if os.MkdirAll(to, 0700) == nil {
				log.Printf("moving %s aside: %v", p, os.Rename(p, filepath.Join(to, filepath.Base(p))))
			}
		}
	}
}

// recoverSwap ends an upgrade that was interrupted, for example by a power failure. The caller
// holds the lock.
func recoverSwap(cfg *Config) error {
	s := readSwap(cfg.OpenTTDDir, gameWorkDir(cfg))
	if s == nil {
		return nil
	}
	if !s.Ready { // old and new files are mixed
		log.Printf("an upgrade of OpenTTD was interrupted, restoring the previous files")
		ctx := context.Background()
		gameService(ctx, cfg, "stop")
		if err := s.undo(); err != nil {
			return err
		}
		if err := gameService(ctx, cfg, "start"); err != nil {
			log.Print(err)
		}
	}
	return os.RemoveAll(s.work)
}

// recoverGame runs when the web service starts.
func (s *server) recoverGame() {
	cfg := *s.cfg
	if real, err := filepath.EvalSymlinks(cfg.OpenTTDDir); err == nil {
		cfg.OpenTTDDir = real
	}
	if readSwap(cfg.OpenTTDDir, gameWorkDir(&cfg)) == nil {
		return
	}
	unlock, ok := lockGame(&cfg)
	if !ok {
		return // the upgrade is running
	}
	defer unlock()
	if err := recoverSwap(&cfg); err != nil {
		log.Printf("interrupted upgrade of OpenTTD: %v", err)
	}
}
