package main

import (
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
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// The live game and the map renderer are OpenTTD with small changes, and they have to be the same
// version as the game server. A release of OpenTTDAdmin has them for one version. For another one this
// server can compile them itself from the official source.
//
// The web service asks systemd to start openttdadmin-client-build@VERSION.service. As root it only
// installs a fixed list of compilers from the system repositories. Everything else runs as the user of
// the game server with the lowest priority. A finished build is tried and then moved to its place in one
// step, so that nothing changes when it fails.

const (
	clientVersion = "16.0" // of the live game and the map renderer in this package
	clientHome    = "/var/lib/OpenTTDAdmin/client"
	clientSource  = "/opt/OpenTTDAdmin/source" // the changes made to OpenTTD
	buildDisk     = 4 << 30
	buildMemory   = 1500 << 20 // for the largest single step
	buildPerJob   = 1000 << 20
)

// gameClient is one live game with its map renderer.
type gameClient struct {
	Version  string    `json:"version"`
	Stamp    string    `json:"stamp,omitempty"` // of the changes it was built with
	Time     time.Time `json:"time"`
	Built    bool      `json:"built"` // on this server
	game     string
	renderer string
}

// builtClient returns the one that was built here for a version, nil when there is none.
func builtClient(home, v string) *gameClient {
	if !gameVersionForm.MatchString(v) {
		return nil
	}
	dir := filepath.Join(home, v)
	b, err := os.ReadFile(filepath.Join(dir, "client.json"))
	c := &gameClient{}
	if err != nil || json.Unmarshal(b, c) != nil || c.Version != v {
		return nil
	}
	c.Built, c.game, c.renderer = true, filepath.Join(dir, "game"), filepath.Join(dir, "renderer")
	return c
}

// clientFor chooses the client for a version of the game server.
func (c *Config) clientFor(home, v string) *gameClient {
	if v != clientVersion {
		if b := builtClient(home, v); b != nil {
			return b
		}
	}
	return &gameClient{Version: clientVersion, game: filepath.Join(c.WebDir, "game"), renderer: c.Renderer}
}

func (s *server) client() *gameClient { return s.cfg.clientFor(clientHome, s.mods.gameVersion()) }

// sourceStamp changes whenever OpenTTDAdmin comes with other changes to OpenTTD.
func sourceStamp(dir string) string {
	h := sha256.New()
	for _, d := range []string{"client", "renderer"} {
		filepath.WalkDir(filepath.Join(dir, d), func(p string, e fs.DirEntry, err error) error {
			if err == nil && e.Type().IsRegular() && filepath.Ext(p) != ".md" {
				b, _ := os.ReadFile(p)
				fmt.Fprintln(h, e.Name(), len(b))
				h.Write(b)
			}
			return nil
		})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// ---- installation of compilers, as root ----

func buildTools(ctx context.Context) error {
	if os.Getuid() != 0 {
		return errors.New("run this as root")
	}
	list := []string{"cmake", "make", "patch", "tar", "xz", "zlib-devel", "xz-devel", "libpng-devel"}
	major, _, _ := strings.Cut(osRelease("VERSION_ID"), ".")
	if major == "9" { // its own compiler and Python are too old
		list = append(list, "gcc-toolset-14-gcc-c++", "python3.12")
	} else {
		list = append(list, "gcc-c++", "python3")
	}
	c := exec.CommandContext(ctx, "dnf", append([]string{"-y", "--setopt=install_weak_deps=False", "install"}, list...)...)
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	return c.Run()
}

func osRelease(key string) string {
	b, _ := os.ReadFile("/etc/os-release")
	for _, l := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(l, "="); ok && k == key {
			return strings.Trim(v, `"`)
		}
	}
	return ""
}

// ---- the build, as the user of the game server ----

func clientState(home string) string { return filepath.Join(home, "build.json") }
func clientWork(home string) string  { return filepath.Join(home, "work") }

type clientBuild struct {
	cfg    *Config
	home   string
	source string
	job    *updateJob
	env    []string
	jobs   int
	tail   lastLines
}

// The share of each step in the whole time, in percent.
var buildSteps = []struct {
	name string
	part int
}{{"tools", 3}, {"source", 2}, {"compiler", 10}, {"map", 30}, {"live", 52}, {"test", 3}}

// step reports the progress. done is the finished part of the step from 0 to 1.
func (b *clientBuild) step(name string, done float64) {
	sum := 0
	for _, s := range buildSteps {
		if s.name == name {
			p := sum + int(float64(s.part)*min(1, max(0, done)))
			if b.job.State != name || p > b.job.Percent {
				b.job.Percent = p
				b.job.set(name)
			}
			return
		}
		sum += s.part
	}
}

// beginClientBuild is the first thing the unit does, before compilers are installed.
func beginClientBuild(cfg *Config, home, v string) error {
	if !gameVersionForm.MatchString(v) {
		return errors.New("usage: openttdadmin client-build VERSION")
	}
	os.RemoveAll(clientWork(home))
	b := &clientBuild{job: &updateJob{Version: v, path: clientState(home)}}
	b.step("tools", 0)
	return nil
}

// endClientBuild runs after the unit in any case and says why it ended when the build could not.
func endClientBuild(home, v, result string) {
	os.RemoveAll(clientWork(home))
	j := readUpdateJob(clientState(home))
	if j == nil || !j.running() || j.Version != v {
		return
	}
	j.path = clientState(home)
	switch {
	case result == "oom-kill":
		j.Error = "cb_memory"
	case result == "timeout":
		j.Error = "cb_slow"
	case result == "success":
		j.Error = "cb_stopped"
	case j.State == "tools":
		out, _ := exec.Command("journalctl", "-u", "openttdadmin-client-build@"+v+".service", "-n", "25", "-o", "cat", "--no-pager").Output()
		j.Error, j.Detail = "cb_tools", strings.TrimSpace(string(out))
	default:
		j.Error = "update_interrupted"
	}
	j.set("failed")
}

func runClientBuild(ctx context.Context, cfg *Config, home, source, v string) error {
	if os.Getuid() == 0 {
		return errors.New("run this as the user of the game server, not as root")
	}
	if !gameVersionForm.MatchString(v) {
		return errors.New("usage: openttdadmin client-build VERSION")
	}
	b := &clientBuild{cfg: cfg, home: home, source: source, job: &updateJob{Version: v, State: "tools", path: clientState(home)}}
	err := b.run(ctx)
	if ctx.Err() != nil {
		return ctx.Err() // stopped, see endClientBuild
	}
	if err != nil {
		var e *updateError
		if !errors.As(err, &e) {
			e = &updateError{"internal", err.Error()}
		}
		b.job.Error, b.job.Detail = e.code, e.detail
		b.job.set("failed")
		return err
	}
	b.job.Percent = 100
	b.job.set("done")
	return nil
}

// availableMemory is what programs can still get without swapping.
func availableMemory() int64 {
	b, _ := os.ReadFile("/proc/meminfo")
	if m := regexp.MustCompile(`(?m)^MemAvailable:\s+(\d+) kB`).FindSubmatch(b); m != nil {
		n, _ := strconv.ParseInt(string(m[1]), 10, 64)
		return n << 10
	}
	return 0
}

func freeDisk(dir string) int64 {
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) != nil {
		return 0
	}
	return int64(st.Bavail) * int64(st.Bsize)
}

func (b *clientBuild) run(ctx context.Context) error {
	work, v := clientWork(b.home), b.job.Version
	path := func(p ...string) string { return filepath.Join(append([]string{work}, p...)...) }
	b.step("source", 0)
	if n := freeDisk(b.home); n < buildDisk {
		return updateFail("cb_disk", fmt.Errorf("%.1f GB", float64(n)/(1<<30)))
	}
	mem := availableMemory()
	if mem < buildMemory {
		return updateFail("cb_little", fmt.Errorf("%d MB", mem>>20))
	}
	b.jobs = int(min(int64(max(1, runtime.NumCPU()-1)), max(1, mem/buildPerJob)))
	for _, d := range []string{"src-map", "src-live", "emsdk", "new/game", "new/renderer/lang", "new/renderer/baseset", "tmp", "ours"} {
		if err := os.MkdirAll(path(d), 0755); err != nil {
			return updateFail("cb_disk", err)
		}
	}
	// An update of OpenTTDAdmin may replace its files meanwhile.
	if err := errors.Join(os.CopyFS(path("ours"), os.DirFS(b.source)), os.CopyFS(path("opengfx"), os.DirFS(filepath.Join(b.cfg.Renderer, "baseset")))); err != nil {
		return updateFail("cb_source", err)
	}
	stamp := sourceStamp(path("ours"))
	b.env = append(os.Environ(), "HOME="+work, "TMPDIR="+path("tmp"), "LC_ALL=C.UTF-8")
	if p := "/opt/rh/gcc-toolset-14/root/usr/bin"; isDir(p) {
		b.env = append(b.env, "PATH="+p+":"+os.Getenv("PATH"))
	}

	// Each has its own changes, and those of the map cannot be compiled for a browser.
	if err := b.getSource(ctx, path("src-map"), path("src-live")); err != nil {
		return err
	}
	if err := b.change(ctx, path("ours/renderer"), path("src-map"), map[string]string{"tileserver.cpp": "src", "modtool.cpp": "src"}); err != nil {
		return err
	}
	if err := b.change(ctx, path("ours/client"), path("src-live"), map[string]string{"pre.js": "os/emscripten", "shell.html": "os/emscripten"}); err != nil {
		return err
	}
	b.step("compiler", 0)
	em, err := b.getCompiler(ctx, path("src-live"), path("emsdk"))
	if err != nil {
		return err
	}

	b.step("map", 0)
	args := []string{"-S", path("src-map"), "-B", path("map"), "-G", "Unix Makefiles", "-DCMAKE_BUILD_TYPE=Release", "-DBUILD_TESTING=OFF", "-DCMAKE_EXE_LINKER_FLAGS=-static-libstdc++ -static-libgcc"}
	for _, p := range []string{"SDL2", "Allegro", "Freetype", "Fontconfig", "Harfbuzz", "ICU", "CURL", "LZO", "Fluidsynth", "OpusFile", "OpenGL"} {
		args = append(args, "-DCMAKE_DISABLE_FIND_PACKAGE_"+p+"=ON")
	}
	if err := b.compile(ctx, "map", path("map"), exec.CommandContext(ctx, "cmake", args...)); err != nil {
		return err
	}

	b.step("live", 0)
	emake := exec.CommandContext(ctx, filepath.Join(em, "emcmake"), "cmake", "-S", path("src-live"), "-B", path("web"), "-G", "Unix Makefiles",
		"-DHOST_BINARY_DIR="+path("map"), "-DCMAKE_BUILD_TYPE=Release", "-DOPTION_USE_ASSERTS=OFF")
	if err := os.MkdirAll(path("web/baseset"), 0755); err != nil {
		return updateFail("cb_disk", err)
	}
	gfx, _ := filepath.Glob(path("opengfx/ogfx*.grf"))
	for _, f := range append(gfx, path("opengfx/opengfx.obg")) {
		if err := copyMode(f, path("web/baseset", filepath.Base(f)), 0644); err != nil {
			return updateFail("cb_source", err)
		}
	}
	if err := b.compile(ctx, "live", path("web"), emake); err != nil {
		return err
	}

	b.step("test", 0)
	if err := b.collect(path("map"), path("web"), path("opengfx"), path("new")); err != nil {
		return updateFail("cb_test", err)
	}
	if err := b.try(ctx, path("new"), path("tmp")); err != nil {
		return updateFail("cb_test", err)
	}
	info, _ := json.Marshal(gameClient{Version: v, Stamp: stamp, Time: time.Now().UTC(), Built: true})
	if err := os.WriteFile(path("new/client.json"), info, 0644); err != nil {
		return updateFail("cb_disk", err)
	}
	return b.place(ctx, path("new"))
}

// getSource downloads the official source and checks it with the list of the release.
func (b *clientBuild) getSource(ctx context.Context, to ...string) error {
	v := b.job.Version
	text, err := fetchText(ctx, gameReleases+"/"+v+"/manifest.yaml")
	if err != nil {
		return err
	}
	top, items := yamlItems(text)
	name := "openttd-" + v + "-source.tar.xz"
	i := slices.IndexFunc(items, func(i map[string]string) bool { return i["id"] == name })
	if top["version"] != v || i < 0 {
		return updateFail("gup_index", nil)
	}
	pkg := filepath.Join(clientWork(b.home), name)
	f, err := os.Create(pkg)
	if err != nil {
		return updateFail("cb_disk", err)
	}
	h := sha256.New()
	err = fetch(ctx, gameReleases+"/"+v+"/"+name, 200<<20, io.MultiWriter(f, h))
	if e := f.Close(); err == nil && e != nil {
		err = updateFail("cb_disk", e)
	}
	if err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != items[i]["sha256sum"] {
		return updateFail("update_damaged", errors.New(name))
	}
	b.step("source", 0.5)
	for _, d := range to {
		if err := b.command(ctx, "cb_source", exec.CommandContext(ctx, "tar", "-xJf", pkg, "-C", d, "--strip-components=1", "--no-same-owner"), nil); err != nil {
			return err
		}
	}
	return nil
}

// change applies a patch of OpenTTDAdmin to the source and puts whole files into their directories.
func (b *clientBuild) change(ctx context.Context, ours, src string, files map[string]string) error {
	c := exec.CommandContext(ctx, "patch", "-p1", "--batch", "--forward", "--no-backup-if-mismatch", "-i", filepath.Join(ours, "openttd.patch"))
	c.Dir = src
	if err := b.command(ctx, "cb_patch", c, nil); err != nil {
		return err
	}
	for name, dir := range files {
		t, err := os.ReadFile(filepath.Join(ours, name))
		if err != nil {
			return updateFail("cb_source", err)
		}
		if name == "shell.html" {
			t = shellVersion.ReplaceAll(t, []byte("${1}"+b.job.Version+"${2}"))
		}
		if err := os.WriteFile(filepath.Join(src, dir, name), t, 0644); err != nil {
			return updateFail("cb_patch", err)
		}
	}
	return nil
}

var (
	shellVersion    = regexp.MustCompile(`(version_string: ')[^']*(')`)
	compilerVersion = regexp.MustCompile(`(?m)^FROM emscripten/emsdk:(\d+\.\d+\.\d+)\s*$`)
	compilerFile    = regexp.MustCompile(`Downloading: (\S+) from \S+, (\d+) Bytes`)
	makePercent     = regexp.MustCompile(`^\[ *(\d+)%\]`)
)

// getCompiler installs the version of Emscripten that this version of OpenTTD is made for.
func (b *clientBuild) getCompiler(ctx context.Context, src, to string) (string, error) {
	t, err := os.ReadFile(filepath.Join(src, "os/emscripten/Dockerfile"))
	m := compilerVersion.FindSubmatch(t)
	if err != nil || m == nil {
		return "", updateFail("cb_patch", errors.New("os/emscripten/Dockerfile"))
	}
	v, pkg := string(m[1]), filepath.Join(clientWork(b.home), "emsdk.tar.gz")
	f, err := os.Create(pkg)
	if err != nil {
		return "", updateFail("cb_disk", err)
	}
	err = fetch(ctx, "https://github.com/emscripten-core/emsdk/archive/refs/tags/"+v+".tar.gz", 50<<20, f)
	if e := f.Close(); err == nil && e != nil {
		err = updateFail("cb_disk", e)
	}
	if err != nil {
		return "", err
	}
	if err := b.command(ctx, "cb_compiler", exec.CommandContext(ctx, "tar", "-xzf", pkg, "-C", to, "--strip-components=1", "--no-same-owner"), nil); err != nil {
		return "", err
	}
	python := "python3"
	for _, p := range []string{"python3.12", "python3.13", "python3.11"} {
		if _, err := exec.LookPath(p); err == nil {
			python = p
			break
		}
	}
	if p, err := exec.LookPath(python); err == nil {
		b.env = append(b.env, "EMSDK_PYTHON="+p)
	}
	// The large archive is most of the work, its size on the disk is the progress.
	var watch context.CancelFunc = func() {}
	for _, verb := range []string{"install", "activate"} {
		c := exec.CommandContext(ctx, python, filepath.Join(to, "emsdk.py"), verb, v)
		c.Dir = to
		err := b.command(ctx, "cb_compiler", c, func(line string) {
			m := compilerFile.FindStringSubmatch(line)
			if m == nil {
				return
			}
			size, _ := strconv.ParseFloat(m[2], 64)
			if size < 100<<20 {
				return
			}
			var wctx context.Context
			watch()
			wctx, watch = context.WithCancel(ctx)
			go b.watchFile(wctx, m[1], size)
		})
		watch()
		if err != nil {
			return "", err
		}
	}
	os.RemoveAll(filepath.Join(to, "downloads"))
	em := filepath.Join(to, "upstream/emscripten")
	if err := copyMode(filepath.Join(src, "os/emscripten/ports/liblzma.py"), filepath.Join(em, "tools/ports/contrib/liblzma.py"), 0644); err != nil {
		return "", updateFail("cb_patch", err)
	}
	b.env = append(b.env, "EM_CONFIG="+filepath.Join(to, ".emscripten"), "EMSDK="+to)
	return em, nil
}

func (b *clientBuild) watchFile(ctx context.Context, name string, size float64) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
		fi, err := os.Stat(name)
		if err != nil {
			if fi, err = os.Stat(name + ".tmp"); err != nil {
				continue
			}
		}
		if ctx.Err() == nil {
			b.step("compiler", 0.7*float64(fi.Size())/size)
		}
	}
}

// compile runs cmake and make in one directory.
func (b *clientBuild) compile(ctx context.Context, name, dir string, configure *exec.Cmd) error {
	if err := b.command(ctx, "cb_compile", configure, nil); err != nil {
		return err
	}
	// The last link is long and has no percents.
	c := exec.CommandContext(ctx, "make", "-C", dir, "-j"+strconv.Itoa(b.jobs), "openttd")
	return b.command(ctx, "cb_compile", c, func(line string) {
		if m := makePercent.FindStringSubmatch(line); m != nil {
			n, _ := strconv.ParseFloat(m[1], 64)
			b.step(name, 0.02+0.88*n/100)
		}
	})
}

// command runs a program and keeps the end of its output for the report of a failure.
func (b *clientBuild) command(ctx context.Context, code string, c *exec.Cmd, each func(string)) error {
	c.Env = b.env
	// Compilers start many programs, a stop has to reach all of them.
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGTERM) }
	c.WaitDelay = 10 * time.Second
	r, w := io.Pipe()
	c.Stdout, c.Stderr = w, w
	b.tail = lastLines{}
	read := make(chan struct{})
	go func() {
		defer close(read)
		sc := bufio.NewScanner(r)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			l := sc.Text()
			fmt.Println(l)
			b.tail.Write([]byte(l + "\n"))
			if each != nil {
				each(l)
			}
		}
		io.Copy(io.Discard, r)
	}()
	err := c.Run()
	w.Close()
	<-read
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		fmt.Fprintf(&b.tail, "%v", err)
		return &updateError{code, b.tail.String()}
	}
	return nil
}

func copyMode(from, to string, mode fs.FileMode) error {
	if err := copyFile(from, to); err != nil {
		return err
	}
	return os.Chmod(to, mode)
}

func gzipFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(to)
	if err != nil {
		return err
	}
	z, _ := gzip.NewWriterLevel(out, gzip.BestCompression)
	_, err = io.Copy(z, in)
	return errors.Join(err, z.Close(), out.Close())
}

// collect puts only the needed files together, in the same form as in a package.
func (b *clientBuild) collect(native, web, opengfx, to string) error {
	for _, e := range []string{"js", "wasm", "data"} {
		if err := gzipFile(filepath.Join(web, "openttd."+e), filepath.Join(to, "game/openttd."+e+".gz")); err != nil {
			return err
		}
	}
	files := map[string]string{filepath.Join(web, "openttd.html"): "game/index.html", filepath.Join(native, "openttd"): "renderer/openttd",
		filepath.Join(native, "lang/english.lng"): "renderer/lang/english.lng"}
	gfx, _ := filepath.Glob(filepath.Join(opengfx, "ogfx*.grf"))
	for _, f := range append(gfx, filepath.Join(opengfx, "opengfx.obg")) {
		files[f] = "renderer/baseset/" + filepath.Base(f)
	}
	for _, n := range []string{"openttd.grf", "no_sound.obs", "no_music.obm"} {
		files[filepath.Join(native, "baseset", n)] = "renderer/baseset/" + n
	}
	for from, name := range files {
		mode := fs.FileMode(0644)
		if name == "renderer/openttd" {
			mode = 0755
		}
		if err := copyMode(from, filepath.Join(to, name), mode); err != nil {
			return err
		}
	}
	exec.Command("strip", filepath.Join(to, "renderer/openttd")).Run()
	return nil
}

// try checks the finished files. The renderer makes a small map. The live game needs a browser, so
// here only its parts are checked and its program is read by the engine that browsers use.
func (b *clientBuild) try(ctx context.Context, dir, tmp string) error {
	have, err := programVersion(ctx, filepath.Join(dir, "renderer/openttd"))
	if err != nil {
		return err
	}
	if have != b.job.Version {
		return fmt.Errorf("the program says it is version %q", have)
	}
	home, list := filepath.Join(tmp, "try"), filepath.Join(tmp, "list")
	if err := errors.Join(os.MkdirAll(home, 0755), os.WriteFile(list, []byte("[]"), 0644)); err != nil {
		return err
	}
	if _, err := runModTool(ctx, b.cfg, filepath.Join(dir, "renderer"), home, "8bpp-optimized", "new", "OPENTTD_MOD_LIST="+list, "OPENTTD_MOD_CLIMATE=0"); err != nil {
		return err
	}
	page, err := os.ReadFile(filepath.Join(dir, "game/index.html"))
	if err != nil {
		return err
	}
	for _, need := range []string{"openttdConfigure", b.job.Version} {
		if !bytes.Contains(page, []byte(need)) {
			return fmt.Errorf("the page of the live game lacks %s", need)
		}
	}
	web := filepath.Join(clientWork(b.home), "web")
	script := `const f=require('fs'),d=process.argv[1];const m=new WebAssembly.Module(f.readFileSync(d+'/openttd.wasm'));` +
		`const js=f.readFileSync(d+'/openttd.js','utf8');for(const n of ['/ws/game','em_openttd_goto','openttd.data'])if(!js.includes(n))throw new Error('missing '+n);` +
		`if(WebAssembly.Module.exports(m).length<5)throw new Error('no exports')`
	node, _ := filepath.Glob(filepath.Join(clientWork(b.home), "emsdk/node/*/bin/node"))
	if len(node) == 0 {
		return errors.New("node is missing")
	}
	if err := b.command(ctx, "cb_test", exec.CommandContext(ctx, node[0], "-e", script, web), nil); err != nil {
		var e *updateError
		if errors.As(err, &e) {
			return errors.New(e.detail)
		}
		return err
	}
	return nil
}

// place makes the new files the current ones and removes those of versions that are not needed.
func (b *clientBuild) place(ctx context.Context, from string) error {
	to, old := filepath.Join(b.home, b.job.Version), filepath.Join(clientWork(b.home), "old")
	if err := os.Rename(to, old); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return updateFail("cb_disk", err)
	}
	if err := os.Rename(from, to); err != nil {
		os.Rename(old, to)
		return updateFail("cb_disk", err)
	}
	have, _ := programVersion(ctx, filepath.Join(b.cfg.OpenTTDDir, "openttd"))
	list, _ := os.ReadDir(b.home)
	for _, e := range list {
		if n := e.Name(); e.IsDir() && gameVersionForm.MatchString(n) && n != b.job.Version && n != have {
			os.RemoveAll(filepath.Join(b.home, n))
		}
	}
	return nil
}

// ---- web interface ----

// clientStatus describes the live game and the map for the page Updates.
func (s *server) clientStatus(have string, games []GameRelease) map[string]any {
	c := s.cfg.clientFor(clientHome, have)
	stamp := sourceStamp(clientSource)
	outdated := func(v string) bool {
		b := builtClient(clientHome, v)
		return b != nil && v != clientVersion && b.Stamp != stamp
	}
	type target struct {
		Version  string `json:"version"`
		Ready    bool   `json:"ready"`
		Outdated bool   `json:"outdated"` // built with older changes
		Next     bool   `json:"next"`     // of a game that is not installed yet
	}
	list := []target{}
	add := func(v string, next bool) {
		if gameVersionForm.MatchString(v) {
			list = append(list, target{v, s.cfg.clientFor(clientHome, v).Version == v, outdated(v), next})
		}
	}
	add(have, false)
	for _, g := range games {
		add(g.Version, true)
	}
	auto, _ := s.db.option("client_auto")
	return map[string]any{"version": c.Version, "built": c.Built, "time": c.Time, "targets": list, "auto": auto == "1",
		"job": s.clientBuilds.status(""), "disk": buildDisk, "memory": buildMemory}
}

func (s *server) postClient(w http.ResponseWriter, r *http.Request, a *Admin, action, v string, on bool) {
	switch action {
	case "auto":
		if err := s.db.setOption("client_auto", map[bool]string{true: "1", false: ""}[on]); err != nil {
			oops(w, err)
			return
		}
		s.log(a, "client_auto", "%s", map[bool]string{true: "on", false: "off"}[on])
	case "cancel":
		j := s.clientBuilds.status("")
		if !j.running() {
			break
		}
		if b, err := exec.CommandContext(r.Context(), "systemctl", "--no-ask-password", "stop", s.clientBuilds.unit(j.Version)).CombinedOutput(); err != nil {
			failDetail(w, http.StatusInternalServerError, "update_start", strings.TrimSpace(string(b)))
			return
		}
		s.log(a, "client_cancel", "%s", j.Version)
	case "install":
		have := s.installed.get(r.Context(), s.cfg)
		if !gameVersionForm.MatchString(v) || v != have && !newerGame(v, have) {
			fail(w, http.StatusBadRequest, "update_version")
			return
		}
		if err := s.startClientBuild(r.Context(), v); err != nil {
			var e *updateError
			if !errors.As(err, &e) {
				oops(w, err)
				return
			}
			failDetail(w, map[bool]int{true: http.StatusConflict, false: http.StatusInternalServerError}[e.code == "update_busy"], e.code, e.detail)
			return
		}
		s.log(a, "client_build", "%s", v)
	default:
		fail(w, http.StatusBadRequest, "bad_request")
		return
	}
	reply(w, map[string]bool{"ok": true})
}

func (s *server) startClientBuild(ctx context.Context, v string) error {
	if s.updates.status(version).running() || s.gameUpdates.status("").running() || s.clientBuilds.status("").running() {
		return updateFail("update_busy", nil)
	}
	return s.clientBuilds.start(ctx, v)
}

// autoClient starts a build after an upgrade of the game, when the administrator wants that.
func (s *server) autoClient(ctx context.Context) {
	if on, _ := s.db.option("client_auto"); on != "1" || !s.game.connected() {
		return
	}
	v := s.installed.get(ctx, s.cfg)
	if !gameVersionForm.MatchString(v) || s.game.snapshot().Game.Version != v || s.cfg.clientFor(clientHome, v).Version == v {
		return
	}
	if j := s.clientBuilds.status(""); j != nil && (j.running() || j.Version == v) {
		return // a failed one is not repeated
	}
	if err := s.startClientBuild(ctx, v); err != nil {
		var e *updateError
		if !errors.As(err, &e) || e.code != "update_busy" {
			log.Printf("build of the live game: %v", err)
		}
		return
	}
	s.db.addAudit("-", "client_build", v)
	s.hub.broadcast("updates", nil)
}
