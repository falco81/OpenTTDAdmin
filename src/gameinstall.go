package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"crypto/rand"
	"encoding/hex"
)

// The first installation of the OpenTTD server.
//
// ./install prepares what needs root: the user, the directory, the service and the firewall. The rest
// runs like an upgrade, as the user of the game server: download, check, configuration, start.

// gameSetup is what the administrator chooses before the installation.
type gameSetup struct {
	Name     string `json:"name"`
	Password string `json:"password"`
	Public   bool   `json:"public"`
	Clients  int    `json:"clients"`
	MapX     int    `json:"mapX"` // as a power of two, like in the configuration of the game
	MapY     int    `json:"mapY"`
	Climate  string `json:"climate"`
	Year     int    `json:"year"`
}

var climates = []string{"temperate", "arctic", "tropic", "toyland"}

func defaultSetup() gameSetup {
	return gameSetup{Name: "OpenTTD server", Clients: 25, MapX: 9, MapY: 9, Climate: "temperate", Year: 1950}
}

func (g *gameSetup) valid() bool {
	return g.Name != "" && len(g.Name) < 80 && len(g.Password) < 33 && cleanText(g.Name) == g.Name && cleanText(g.Password) == g.Password && utf8.ValidString(g.Name+g.Password) &&
		g.Clients >= 2 && g.Clients <= 255 && g.MapX >= 6 && g.MapX <= 12 && g.MapY >= 6 && g.MapY <= 12 && slices.Contains(climates, g.Climate) && g.Year >= 1 && g.Year <= 5000
}

func setupFile(cfg *Config) string { return gameWorkDir(cfg) + ".setup.json" }

// write leaves the choice for the installation, which runs in its own process.
func (g *gameSetup) write(cfg *Config) error {
	b, _ := json.Marshal(g)
	os.Remove(setupFile(cfg))
	return os.WriteFile(setupFile(cfg), b, 0600)
}

func readSetup(cfg *Config) gameSetup {
	g := gameSetup{}
	b, err := os.ReadFile(setupFile(cfg))
	os.Remove(setupFile(cfg)) // it may hold the password
	if err != nil || json.Unmarshal(b, &g) != nil || !g.valid() {
		return defaultSetup()
	}
	return g
}

func gameMissing(cfg *Config) bool {
	_, err := os.Lstat(filepath.Join(cfg.OpenTTDDir, "openttd"))
	return errors.Is(err, os.ErrNotExist)
}

// iniSet changes one value of a configuration file of OpenTTD.
func iniSet(text, section, key, value string) string {
	line := strings.TrimRight(key+" = "+value, " ")
	lines, at := strings.Split(strings.TrimRight(text, "\n"), "\n"), -1
	for i, l := range lines {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "[") {
			if at >= 0 {
				break
			}
			if l == "["+section+"]" {
				at = i
			}
			continue
		}
		if k, _, _ := strings.Cut(l, "="); at >= 0 && strings.TrimSpace(k) == key {
			lines[i] = line
			return strings.Join(lines, "\n") + "\n"
		}
	}
	if at < 0 {
		return strings.TrimLeft(strings.Join(lines, "\n")+"\n\n["+section+"]\n"+line+"\n", "\n")
	}
	return strings.Join(slices.Insert(lines, at+1, line), "\n") + "\n"
}

// withScript makes the game script of OpenTTDAdmin a part of all new maps, so that editing works at once.
func withScript(text string) string {
	out, in := []string{}, false
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(l, "[") {
			in = l == "[game_scripts]"
		} else if in && strings.HasPrefix(l, "none") {
			continue
		}
		out = append(out, l)
	}
	return iniSet(strings.Join(out, "\n"), "game_scripts", scriptName, "")
}

func portOf(addr, standard string) string {
	if _, p, err := net.SplitHostPort(addr); err == nil {
		return p
	}
	return standard
}

// configured returns the three configuration files of the server with the choice in them.
func configured(files map[string]string, g gameSetup, cfg *Config, admin string) map[string]string {
	set := func(file, section, key, value string) { files[file] = iniSet(files[file], section, key, value) }
	const main, private, secrets = "openttd.cfg", "private.cfg", "secrets.cfg"
	visible := "local"
	if g.Public {
		visible = "public"
	}
	for _, v := range [][3]string{
		{"network", "server_port", portOf(cfg.GameAddr, "3979")},
		{"network", "server_admin_port", portOf(cfg.AdminAddr, "3977")},
		{"network", "server_game_type", visible},
		{"network", "max_clients", strconv.Itoa(g.Clients)},
		{"gui", "autosave_on_exit", "true"},
		{"game_creation", "map_x", strconv.Itoa(g.MapX)},
		{"game_creation", "map_y", strconv.Itoa(g.MapY)},
		{"game_creation", "landscape", g.Climate},
		{"game_creation", "starting_year", strconv.Itoa(g.Year)},
	} {
		set(main, v[0], v[1], v[2])
	}
	files[main] = withScript(files[main])
	set(private, "network", "server_name", `"`+g.Name+`"`)
	if g.Password != "" {
		set(secrets, "network", "server_password", `"`+g.Password+`"`)
	}
	set(secrets, "network", "admin_password", admin)
	return files
}

// doGameInstall installs the game server into the directory that ./install has prepared.
func (u *gameUpgrade) doInstall(ctx context.Context) error {
	b, _ := exec.CommandContext(ctx, "systemctl", "show", "-p", "LoadState", "--value", u.cfg.Service).Output()
	if strings.TrimSpace(string(b)) != "loaded" {
		return updateFail("gin_service", nil)
	}
	setup := readSetup(u.cfg)
	if err := u.prepare(ctx); err != nil {
		return err
	}
	u.job.set("install")
	if err := u.addGraphics(); err != nil {
		return updateFail("gin_config", err)
	}
	if err := u.addConfig(ctx, setup); err != nil {
		return updateFail("gin_config", err)
	}
	if err := writable(u.cfg.OpenTTDDir, u.swap.Files); err != nil {
		return err
	}
	// From here on a stop of this program must not leave half of the files.
	ctx = context.WithoutCancel(ctx)
	_, err := os.Lstat(filepath.Join(u.cfg.OpenTTDDir, "save"))
	noSaves := errors.Is(err, os.ErrNotExist)
	if err := u.swap.run(); err != nil {
		return u.takeAway(ctx, noSaves, err)
	}
	u.job.set("restart")
	if err := u.firstStart(ctx); err != nil {
		return u.takeAway(ctx, noSaves, err)
	}
	return os.RemoveAll(u.swap.work)
}

// addGraphics adds OpenGFX, which the program does not bring. The map needs it as well, so it is a part of OpenTTDAdmin.
func (u *gameUpgrade) addGraphics() error {
	if slices.Contains(u.swap.Files, "baseset/opengfx.obg") {
		return nil
	}
	from := filepath.Join(u.cfg.Renderer, "baseset")
	list, err := filepath.Glob(filepath.Join(from, "ogfx*.grf"))
	if err != nil {
		return err
	}
	for _, p := range append(list, filepath.Join(from, "opengfx.obg")) {
		if err := u.add("baseset/"+filepath.Base(p), 0644, func(to string) error { return copyFile(p, to) }); err != nil {
			return err
		}
	}
	return nil
}

func (u *gameUpgrade) add(name string, mode fs.FileMode, make func(string) error) error {
	to := filepath.Join(u.swap.work, "new", name)
	if err := make(to); err != nil {
		return err
	}
	if !slices.Contains(u.swap.Files, name) {
		u.swap.Files = append(u.swap.Files, name)
	}
	return os.Chmod(to, mode)
}

// addConfig lets the new program write its own standard configuration and changes only what matters.
// Files that are already there, such as from a backup, are kept and get just a missing admin password.
func (u *gameUpgrade) addConfig(ctx context.Context, setup gameSetup) error {
	dir := filepath.Join(u.swap.work, "setup")
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	c, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(c, filepath.Join(u.swap.work, "new", "openttd"), "-X", "-c", filepath.Join(dir, "openttd.cfg"), "-v", "null:ticks=1", "-s", "null", "-m", "null", "-b", "null")
	cmd.Dir, cmd.Env = dir, append(os.Environ(), "HOME="+dir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, bytes.TrimSpace(out[:min(len(out), 1000)]))
	}
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return err
	}
	admin, files := hex.EncodeToString(random), map[string]string{}
	for _, n := range []string{"openttd.cfg", "private.cfg", "secrets.cfg"} {
		b, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil {
			return fmt.Errorf("the program wrote no configuration: %w", err)
		}
		files[n] = string(b)
	}
	if _, err := os.Stat(filepath.Join(u.cfg.OpenTTDDir, "openttd.cfg")); err == nil {
		for n := range files {
			if b, err := os.ReadFile(filepath.Join(u.cfg.OpenTTDDir, n)); err == nil {
				files[n] = string(b)
			}
		}
		if have, _ := u.cfg.gameSecret("admin_password"); have == "" {
			files["secrets.cfg"] = iniSet(files["secrets.cfg"], "network", "admin_password", admin)
		}
	} else {
		files = configured(files, setup, u.cfg, admin)
	}
	for n, text := range files {
		if err := u.add(n, 0600, func(to string) error { return writeFile(to, strings.NewReader(text)) }); err != nil {
			return err
		}
	}
	return nil
}

func (u *gameUpgrade) firstStart(ctx context.Context) error {
	if err := gameService(ctx, u.cfg, "start"); err != nil {
		return err
	}
	watch, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	go u.watchService(watch, cancel)
	i, err := u.waitGame(watch, 0, 15*time.Minute) // a large map takes its time
	if e := context.Cause(watch); e != nil {
		return e
	}
	if err != nil {
		return err
	}
	if i.Version != u.job.Version {
		return fmt.Errorf("the service runs OpenTTD %s instead of %s", i.Version, u.job.Version)
	}
	time.Sleep(5 * time.Second)
	if n := u.game.snapshot().Game; !n.Connected {
		return errors.New("the game server ended shortly after its start: " + n.Error)
	}
	return nil
}

// takeAway removes a server that did not start, so that the installation can be tried again.
func (u *gameUpgrade) takeAway(ctx context.Context, saves bool, cause error) error {
	tail, _ := exec.CommandContext(ctx, "journalctl", "-u", u.cfg.Service, "-n", "15", "--no-pager", "-o", "cat").Output()
	detail := strings.TrimSpace(cause.Error() + "\n\n" + strings.ToValidUTF8(string(tail), ""))
	err := gameService(ctx, u.cfg, "stop")
	if e := u.swap.undo(); err == nil {
		err = e
	}
	if saves { // there were none before
		os.RemoveAll(filepath.Join(u.cfg.OpenTTDDir, "save"))
	}
	if err != nil {
		detail = err.Error() + "\n\n" + detail
	} else {
		os.RemoveAll(u.swap.work)
	}
	return &updateError{"gin_start", detail}
}
