// OpenTTDAdmin is a web administration interface for an OpenTTD dedicated server.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

var version = "dev"

// DBConfig holds the database connection.
type DBConfig struct {
	Address  string `json:"address"` // host:port or an absolute socket path
	Name     string `json:"name"`
	User     string `json:"user"`
	Password string `json:"password"`
}

// Config is read from /etc/OpenTTDAdmin/config.json.
type Config struct {
	Listen     string   `json:"listen"`
	GameAddr   string   `json:"game_address"`
	AdminAddr  string   `json:"admin_address"`
	OpenTTDDir string   `json:"openttd_dir"`
	Service    string   `json:"openttd_service"`
	WebDir     string   `json:"web_dir"`
	Renderer   string   `json:"renderer_dir"`
	DB         DBConfig `json:"database"`

	path string
}

func loadConfig(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	c := &Config{Listen: "127.0.0.1:8090", GameAddr: "127.0.0.1:3979", AdminAddr: "127.0.0.1:3977",
		OpenTTDDir: "/opt/OpenTTD", Service: "openttd.service", WebDir: "/opt/OpenTTDAdmin/web", Renderer: "/opt/OpenTTDAdmin/renderer"}
	c.path = path
	if err := json.Unmarshal(b, c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// adminPassword reads the current password straight from OpenTTD's own configuration.
func (c *Config) adminPassword() (string, error) {
	v, err := c.gameSecret("admin_password")
	if err == nil && v == "" {
		err = errors.New("admin_password is missing in secrets.cfg")
	}
	return v, err
}

// gameSecret returns a value of secrets.cfg, empty when it is not set.
func (c *Config) gameSecret(name string) (string, error) {
	f, err := os.Open(filepath.Join(c.OpenTTDDir, "secrets.cfg"))
	if err != nil {
		return "", err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if k, v, ok := strings.Cut(sc.Text(), "="); ok && strings.TrimSpace(k) == name {
			return unquote(strings.TrimSpace(v)), nil
		}
	}
	return "", sc.Err()
}

func main() {
	log.SetFlags(0)
	cfgPath := flag.String("config", "/etc/OpenTTDAdmin/config.json", "configuration file")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, `OpenTTDAdmin %s

Usage: openttdadmin [--config FILE] COMMAND

Commands:
  serve              run the web service
  set-password NAME  create an administrator or reset a password (read from standard input)
  update VERSION     download, verify and install a release (as root, used by the web interface)
  game-update VERSION
                     back up the game server and upgrade it to an official OpenTTD release,
                     or install it if there is none yet
                     (as the user of the game server, used by the web interface)
  client-build VERSION
                     compile the live game and the map renderer for a version of OpenTTD
                     (as the user of the game server, used by the web interface)
  restore FILE [--yes] [--only app|game] [--password-file FILE]
                     show what is in a backup, with --yes put it back (as root)
  migrate            create or update the database tables
  version            print the version
`, version)
	}
	flag.Parse()
	if flag.Arg(0) == "version" {
		fmt.Println(version)
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	var err error
	switch flag.Arg(0) {
	case "game-update":
		var cfg *Config
		if cfg, err = loadConfig(*cfgPath); err == nil {
			var db *store
			if db, err = openStore(ctx, cfg.DB); err == nil {
				err = runGameUpdate(ctx, cfg, db, flag.Arg(1))
			}
		}
	case "build-tools":
		if err = buildTools(ctx); ctx.Err() != nil {
			err = nil // it was stopped
		}
	case "client-build":
		var cfg *Config
		if cfg, err = loadConfig(*cfgPath); err != nil {
			break
		}
		switch flag.Arg(1) {
		case "--begin": // the parts of the service, before and after the build
			err = beginClientBuild(cfg, clientHome, flag.Arg(2))
		case "--end":
			endClientBuild(clientHome, flag.Arg(2), os.Getenv("SERVICE_RESULT"))
		default:
			if err = runClientBuild(ctx, cfg, clientHome, clientSource, flag.Arg(1)); ctx.Err() != nil {
				err = nil
			}
		}
	case "restore":
		var cfg *Config
		if cfg, err = loadConfig(*cfgPath); err == nil {
			err = runRestore(ctx, cfg, flag.Args()[1:])
		}
	case "serve", "migrate", "set-password", "update":
		var cfg *Config
		var db *store
		if cfg, err = loadConfig(*cfgPath); err != nil {
			break
		}
		if db, err = openStore(ctx, cfg.DB); err != nil {
			break
		}
		switch flag.Arg(0) {
		case "serve":
			err = serve(ctx, cfg, db)
		case "set-password":
			err = setPassword(db, flag.Arg(1))
		case "update":
			err = runUpdate(ctx, db, flag.Arg(1))
		}
	default:
		flag.Usage()
		os.Exit(2)
	}
	if err != nil {
		log.Fatal("error: ", err)
	}
}

func setPassword(db *store, name string) error {
	if !adminName.MatchString(name) {
		return errors.New("the name must have 2-32 letters, digits, dots, dashes or underscores")
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	pw := strings.TrimRight(line, "\r\n")
	if pw == "" && err != nil {
		return errors.New("no password on standard input")
	}
	if validPassword(pw) != nil {
		return errors.New("the password must have at least 10 characters")
	}
	_, err = db.db.Exec(`INSERT INTO admins (name,password,created) VALUES (?,?,?) ON DUPLICATE KEY UPDATE password=VALUES(password)`, name, hashPassword(pw), time.Now().UTC())
	if err != nil {
		return err
	}
	_, err = db.db.Exec(`DELETE s FROM sessions s JOIN admins a ON a.id=s.admin_id WHERE a.name=?`, name)
	return err
}

func serve(ctx context.Context, cfg *Config, db *store) error {
	ctx, quit := context.WithCancel(ctx)
	defer quit()
	hub := newHub()
	s := &server{quit: quit, cfg: cfg, db: db, hub: hub, limit: newThrottle(), gameUpdates: updates{game: true}, clientBuilds: updates{client: true}}
	s.maps.srv = s
	s.backups = backups{srv: s, dir: backupState}
	s.mods.srv, s.pictures.srv, s.addons.srv = s, s, s
	s.pictures.tidy()
	s.geo.load()
	s.messages = messages{srv: s, turn: map[string]int{}, sent: map[string]time.Time{}, firsts: map[uint32]bool{}}
	if err := s.messages.load(); err != nil {
		return err
	}
	s.rules = rules{srv: s, mapLoads: -1, warned: map[string]*warnings{}, spoke: map[uint32][]time.Time{}}
	if err := s.rules.load(); err != nil {
		return err
	}
	s.rules.loadWarnings()
	s.rules.loadPenalties()
	s.history = history{srv: s, here: map[uint32]*visit{}}
	if err := s.loadRoleDefs(); err != nil {
		return err
	}
	if err := s.loadRoles(); err != nil {
		return err
	}
	s.game = newGame(cfg.AdminAddr, cfg.adminPassword, hub)
	s.loadBadges()
	s.game.bare = s.badges.bare
	s.game.onRcon = func(cmd string) { s.rules.names.given(cmd, s.badges.bare) }
	s.game.onChat = s.recordChat
	s.game.onTell = func(id uint32, text string) { s.history.told("answer", []uint32{id}, 0, text) }
	s.game.onClient = func(c Client) { s.rememberPlayer(ctx, c) }
	s.game.onClosed = s.forgetCompany
	s.game.isOpen = s.open.shown
	s.game.powers = s.powers.of
	s.game.missing = func() bool { return gameMissing(cfg) }
	if err := s.loadOpen(); err != nil {
		return err
	}
	s.game.onReady = func() {
		s.giveConsole(ctx)
		s.applyManaged(ctx)
	}
	if err := s.loadMeta(); err != nil {
		return err
	}
	go s.game.run(ctx)
	go s.game.watchScript(ctx)
	go s.maps.run(ctx)
	go hub.stateLoop(ctx, s.game.snapshot)
	go s.background(ctx)
	go s.watchOpen(ctx)
	go s.watchBadges(ctx)
	go s.watchPowers(ctx)
	go s.watchStatus(ctx)
	go s.watchUpdates(ctx)
	go s.recoverGame()
	go s.backups.watch(ctx)
	go s.messages.watch(ctx)
	go s.rules.watch(ctx)
	go s.history.watch(ctx)
	go s.mods.recover(ctx)

	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: s.routes(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		srv.Shutdown(c)
		srv.Close()
	}()
	log.Printf("OpenTTDAdmin %s listening on %s", version, cfg.Listen)
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func (s *server) background(ctx context.Context) {
	sample, clean := time.NewTicker(5*time.Minute), time.NewTicker(time.Hour)
	defer sample.Stop()
	defer clean.Stop()
	first := time.After(20 * time.Second)
	take := func() {
		if snap := s.game.snapshot(); snap.Game.Connected {
			if err := s.db.sample(snap.Companies); err != nil {
				log.Printf("statistics: %v", err)
			}
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-first:
			take()
		case <-sample.C:
			take()
		case <-clean.C:
			s.db.cleanup()
		}
	}
}
