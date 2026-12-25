package main

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

/* ---- the copy of the database ---- */

// notCopied are tables that belong to the running installation only.
var notCopied = []string{"sessions", "schema_version"}

func (s *store) tables(ctx context.Context) (map[string][]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT table_name, column_name FROM information_schema.columns WHERE table_schema=DATABASE() ORDER BY table_name, ordinal_position`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var t, c string
		if err := rows.Scan(&t, &c); err != nil {
			return nil, err
		}
		if !slices.Contains(notCopied, t) {
			out[t] = append(out[t], c)
		}
	}
	return out, rows.Err()
}

type dumpHead struct {
	App    string `json:"app"`
	Schema int    `json:"schema"`
}

type dumpTable struct {
	Table   string   `json:"table"`
	Columns []string `json:"columns"`
}

// dump writes all tables as they are at one moment, one JSON value on a line.
func (s *store) dump(ctx context.Context, c DBConfig, to string) (map[string]int, error) {
	db, err := sql.Open("mysql", dataSource(c, false)) // times stay texts
	if err != nil {
		return nil, err
	}
	defer db.Close()
	tables, err := s.tables(ctx)
	if err != nil {
		return nil, err
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	f, err := os.OpenFile(to, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	z := gzip.NewWriter(f)
	e := json.NewEncoder(z)
	e.SetEscapeHTML(false)
	e.Encode(dumpHead{"OpenTTDAdmin", len(migrations)})
	counts := map[string]int{}
	names := []string{}
	for t := range tables {
		names = append(names, t)
	}
	slices.Sort(names)
	for _, t := range names {
		cols := tables[t]
		if err := e.Encode(dumpTable{t, cols}); err != nil {
			return nil, err
		}
		counts[t] = 0
		rows, err := tx.QueryContext(ctx, "SELECT `"+strings.Join(cols, "`,`")+"` FROM `"+t+"`")
		if err != nil {
			return nil, err
		}
		v, at := make([]*string, len(cols)), make([]any, len(cols))
		for i := range v {
			at[i] = &v[i]
		}
		for rows.Next() {
			if err = rows.Scan(at...); err == nil {
				err = e.Encode(v)
			}
			if err != nil {
				rows.Close()
				return nil, err
			}
			counts[t]++
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	for _, end := range []error{e.Encode("end"), z.Close(), f.Close()} {
		if end != nil {
			return nil, end
		}
	}
	return counts, nil
}

type dumpInfo struct {
	head   dumpHead
	counts map[string]int
	admins int
	sealed []string
}

var sealedText = regexp.MustCompile(sealMark + `[A-Za-z0-9+/=]+`)

// readDump reads a copy of the database to its last line.
func readDump(p string, use func(t *dumpTable, row []*string) error) (*dumpInfo, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	z, err := gzip.NewReader(bufio.NewReader(f))
	if err != nil {
		return nil, err
	}
	d := &dumpInfo{counts: map[string]int{}}
	j := json.NewDecoder(z)
	if err := j.Decode(&d.head); err != nil || d.head.App != "OpenTTDAdmin" {
		return nil, updateFail("bak_not_backup", err)
	}
	var t *dumpTable
	for {
		var line json.RawMessage
		if err := j.Decode(&line); err != nil {
			return nil, updateFail("bak_damaged", err)
		}
		switch line[0] {
		case '"':
			if _, err := io.Copy(io.Discard, z); err != nil { // checks the sum of the whole file
				return nil, updateFail("bak_damaged", err)
			}
			return d, nil
		case '{':
			t = &dumpTable{}
			if err := json.Unmarshal(line, t); err != nil {
				return nil, updateFail("bak_damaged", err)
			}
			d.counts[t.Table] = 0
		default:
			var row []*string
			if err := json.Unmarshal(line, &row); err != nil || t == nil || len(row) != len(t.Columns) {
				return nil, updateFail("bak_damaged", err)
			}
			d.counts[t.Table]++
			switch t.Table {
			case "admins":
				d.admins++
			case "options", "backup_targets":
				for _, v := range row {
					if v != nil {
						d.sealed = append(d.sealed, sealedText.FindAllString(*v, -1)...)
					}
				}
			}
			if use != nil {
				if err := use(t, row); err != nil {
					return nil, err
				}
			}
		}
	}
}

func keyFrom(p string) (*sealer, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	k, err := hex.DecodeString(strings.TrimSpace(string(b)))
	if err != nil {
		return nil, err
	}
	return newSealer(k)
}

// secrets opens every sealed value with the key from the backup.
func (d *dumpInfo) secrets(key string) (int, error) {
	s, err := keyFrom(key)
	if err != nil {
		return 0, err
	}
	for _, v := range d.sealed {
		if _, err := s.open(v); err != nil {
			return 0, err
		}
	}
	return len(d.sealed), nil
}

// load replaces the contents of the database in one transaction. Sealed values are sealed again
// with the key of this server.
func (s *store) load(ctx context.Context, dump string, from, to *sealer) error {
	tables, err := s.tables(ctx)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for t := range tables {
		if _, err := tx.ExecContext(ctx, "DELETE FROM `"+t+"`"); err != nil {
			return err
		}
	}
	var now *dumpTable
	var args []any
	n := 0
	flush := func() error {
		if n == 0 {
			return nil
		}
		one := "(" + strings.TrimSuffix(strings.Repeat("?,", len(now.Columns)), ",") + "),"
		_, err := tx.ExecContext(ctx, "INSERT INTO `"+now.Table+"` (`"+strings.Join(now.Columns, "`,`")+"`) VALUES "+strings.TrimSuffix(strings.Repeat(one, n), ","), args...)
		args, n = args[:0], 0
		return err
	}
	_, err = readDump(dump, func(t *dumpTable, row []*string) error {
		if t != now {
			if err := flush(); err != nil {
				return err
			}
			for _, c := range t.Columns {
				if !slices.Contains(tables[t.Table], c) {
					return updateFail("bak_newer", fmt.Errorf("%s.%s", t.Table, c))
				}
			}
			now = t
		}
		for _, v := range row {
			if v == nil {
				args = append(args, nil)
				continue
			}
			if t.Table == "options" || t.Table == "backup_targets" {
				x := sealedText.ReplaceAllStringFunc(*v, func(old string) string {
					p, err := from.open(old)
					if err != nil {
						return "" // it cannot be used any more, it has to be entered again
					}
					return to.seal(p)
				})
				v = &x
			}
			args = append(args, *v)
		}
		if n++; n == 200 {
			return flush()
		}
		return nil
	})
	if err == nil {
		err = flush()
	}
	if err == nil {
		_, err = tx.ExecContext(ctx, `DELETE FROM sessions`)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

/* ---- opening a backup ---- */

// unpackBackup opens a backup into a new directory and checks every file with the manifest.
func unpackBackup(ctx context.Context, file, to string, passwords ...string) (*manifest, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r, err := unlock(f, passwords...)
	if err != nil {
		return nil, err
	}
	z, err := gzip.NewReader(ctxReader{ctx, bufio.NewReaderSize(r, 1<<20)})
	if err != nil {
		return nil, updateFail("bak_wrong_password", nil) // noise that looked like the right beginning
	}
	if err := os.Mkdir(to, 0700); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(to)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	found, left := map[string]backupFile{}, freeSpace(to)-spareSpace
	bad := func(err error) (*manifest, error) { return nil, updateFail("bak_damaged", err) }
	for t := tar.NewReader(z); ; {
		h, err := t.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return bad(err)
		}
		name, ok := strings.CutPrefix(h.Name, "OpenTTDAdmin-backup/")
		if !ok || !filepath.IsLocal(name) || filepath.Clean(name) != name || h.Typeflag != tar.TypeReg {
			return bad(fmt.Errorf("unexpected file %q", h.Name))
		}
		if _, ok := found[name]; ok {
			return bad(fmt.Errorf("%q is there twice", name))
		}
		if left -= h.Size; left < 0 {
			return nil, updateFail("bak_space", nil)
		}
		if err := root.MkdirAll(filepath.Dir(name), 0700); err != nil {
			return nil, err
		}
		out, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return nil, err
		}
		sum := sha256.New()
		n, err := io.Copy(io.MultiWriter(out, sum), t)
		if e := out.Close(); e != nil {
			return nil, e
		}
		if err != nil {
			return bad(err)
		}
		root.Chtimes(name, h.ModTime, h.ModTime)
		if h.Mode&0111 != 0 {
			root.Chmod(name, 0700)
		}
		found[name] = backupFile{hex.EncodeToString(sum.Sum(nil)), n}
	}
	if _, err := io.Copy(io.Discard, z); err != nil {
		return bad(err)
	}
	m := &manifest{}
	b, err := root.ReadFile("manifest.json")
	if err != nil || json.Unmarshal(b, m) != nil || m.App != "OpenTTDAdmin" {
		return bad(errors.New("manifest.json"))
	}
	delete(found, "manifest.json")
	for n, x := range m.Files {
		if found[n] != x {
			return bad(fmt.Errorf("%s differs", n))
		}
	}
	if len(found) != len(m.Files) {
		return bad(errors.New("there are files that are not in the manifest"))
	}
	return m, nil
}

/* ---- restoring ---- */

func (b *backups) beforeDir() string { return filepath.Join(b.dir, "before-restore") }

// restore puts a backup back. What is here now is saved first. The game goes first, because it can
// be returned when it fails; the database is replaced in one step at the end.
func (b *backups) restore(ctx context.Context, file, password, by string, app, game bool) error {
	const whole = 5
	now, old, err := b.passwords()
	if err != nil {
		now = "" // the key of this server is damaged, the entered password must do
	}
	work, clean, err := b.workDir()
	if err != nil {
		return err
	}
	defer clean()
	b.step(1, whole, "open", filepath.Base(file))
	in := filepath.Join(work, "in")
	m, err := unpackBackup(ctx, file, in, password, now, old)
	if err != nil {
		return err
	}
	if m.Schema > len(migrations) {
		return updateFail("bak_newer", errors.New(m.Version))
	}
	have, _ := programVersion(ctx, filepath.Join(b.srv.cfg.OpenTTDDir, "openttd"))
	if game && newerGame(m.OpenTTD, have) {
		return updateFail("bak_newer_game", fmt.Errorf("%s, %s", m.OpenTTD, have))
	}
	if app {
		d, err := readDump(filepath.Join(in, "database.json.gz"), nil)
		if err != nil {
			return err
		}
		if d.admins == 0 {
			return updateFail("bak_no_admin", nil)
		}
	}
	if game && m.Save {
		if err := b.readable(ctx, filepath.Join(in, gameSave), work); err != nil {
			return updateFail("bak_unreadable", err)
		}
	}

	if now == "" {
		now = password
	}
	b.step(2, whole, "before", "")
	if err := os.MkdirAll(b.beforeDir(), 0700); err != nil {
		return err
	}
	bm, before, err := b.build(ctx, b.beforeDir(), now, true, func(int, string) {})
	if err != nil {
		return err
	}
	log.Printf("backup: the state before the restore is in %s", before)
	b.keepBefore()

	// Nothing may stop the work in the middle from here on.
	ctx = context.WithoutCancel(ctx)
	if game {
		b.step(3, whole, "game_back", "")
		if err := b.restoreGame(ctx, filepath.Join(in, "openttd"), m, have, false); err != nil {
			log.Printf("backup: the game could not be restored, returning to the previous one: %v", err)
			code, detail := codeOf(err)
			why := strings.TrimSpace(strings.TrimPrefix(code, "internal") + " " + detail)
			back := filepath.Join(work, "back")
			if _, e := unpackBackup(ctx, before, back, now); e != nil {
				return updateFail("bak_restore_broken", fmt.Errorf("%s. %w", why, e))
			}
			if e := b.restoreGame(ctx, filepath.Join(back, "openttd"), bm, have, true); e != nil {
				return updateFail("bak_restore_broken", fmt.Errorf("%s. %w", why, e))
			}
			return updateFail("bak_restore_back", errors.New(why))
		}
	}
	if app {
		b.step(4, whole, "database_back", "")
		from, err := keyFrom(filepath.Join(in, "secrets.key"))
		if err != nil {
			return err
		}
		to, _, err := loadSealer(b.dir)
		if err != nil {
			return err
		}
		if err := b.srv.db.load(ctx, filepath.Join(in, "database.json.gz"), from, to); err != nil {
			return updateFail("bak_database_back", err)
		}
	}
	b.step(5, whole, "done", "")
	if err := b.srv.db.addAudit(by, "backup_restore", m.File); err != nil {
		log.Printf("audit: %v", err)
	}
	if app {
		b.mu.Lock()
		b.job.Restart = true // the running service still has the old state in its memory
		b.mu.Unlock()
	}
	return nil
}

func (b *backups) keepBefore() {
	list, _ := filepath.Glob(filepath.Join(b.beforeDir(), "*.tar.gz.enc"))
	slices.SortFunc(list, func(x, y string) int { return modTime(y).Compare(modTime(x)) })
	for _, p := range list[min(len(list), keepBackups):] {
		os.Remove(p)
	}
}

// ownPorts are settings of this server that this program relies on.
var ownPorts = regexp.MustCompile(`(?m)^(server_port|server_admin_port) *=.*$`)

func keepPorts(restored, current []byte) []byte {
	have := map[string]string{}
	for _, l := range ownPorts.FindAllString(string(current), -1) {
		k, _, _ := strings.Cut(l, "=")
		have[strings.TrimSpace(k)] = l
	}
	return ownPorts.ReplaceAllFunc(restored, func(l []byte) []byte {
		k, _, _ := strings.Cut(string(l), "=")
		if v, ok := have[strings.TrimSpace(k)]; ok {
			return []byte(v)
		}
		return l
	})
}

// restoreGame replaces the configuration and the saved games of the game server and makes sure
// that it goes on with the game from the backup.
func (b *backups) restoreGame(ctx context.Context, from string, m *manifest, have string, scripts bool) error {
	cfg, srv := b.srv.cfg, b.srv
	loads := srv.game.snapshot().Game.Loads
	if srv.game.connected() {
		srv.game.rcon(ctx, "say "+quote("The server restarts in a few seconds and goes back to a backup."))
		time.Sleep(5 * time.Second)
	}
	if err := gameService(ctx, cfg, "stop"); err != nil {
		gameService(ctx, cfg, "start")
		return updateFail("gup_stop", err)
	}
	err := filepath.WalkDir(from, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(from, p)
		if err != nil {
			return err
		}
		to, first := filepath.Join(cfg.OpenTTDDir, rel), strings.Split(filepath.ToSlash(rel), "/")[0]
		switch {
		case strings.HasSuffix(rel, ".cfg") && first == rel:
			text, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			if current, err := os.ReadFile(to); err == nil {
				text = keepPorts(text, current)
			}
			mode := os.FileMode(0600)
			if fi, err := os.Stat(to); err == nil {
				mode = fi.Mode().Perm()
			}
			if err := writeFile(to, strings.NewReader(string(text))); err != nil {
				return err
			}
			return os.Chmod(to, mode)
		case first == "save":
			// Copied below.
		default: // the start script and the add-ons only where they are missing
			if _, err := os.Lstat(to); err == nil {
				return nil
			}
		}
		if err := makeDirs(filepath.Dir(to)); err != nil {
			return err
		}
		if err := copyFile(p, to); err != nil {
			return err
		}
		fi, err := os.Stat(p)
		if err != nil {
			return err
		}
		mode, at := os.FileMode(0644), fi.ModTime()
		if fi.Mode()&0100 != 0 {
			mode = 0755
		}
		if "openttd/"+filepath.ToSlash(rel) == gameSave {
			at = time.Now() // start scripts often choose the newest save
		}
		os.Chtimes(to, at, at)
		return os.Chmod(to, mode)
	})
	if err != nil {
		return err
	}
	u := &gameUpgrade{cfg: cfg, srv: srv, game: srv.game, job: &updateJob{Version: have}, start: filepath.Join(from, "save", "autosave", "exit.sav")}
	if !m.Save || m.Game == nil { // it is not known which game it is
		if err := gameService(ctx, cfg, "start"); err != nil {
			return err
		}
		watch, cancel := context.WithCancelCause(ctx)
		defer cancel(nil)
		go u.watchService(watch, cancel)
		if _, err := u.waitGame(watch, loads, 5*time.Minute); err != nil {
			if e := context.Cause(watch); e != nil {
				return e
			}
			return err
		}
		if m.Save {
			return u.loadSaved(ctx)
		}
		return nil
	}
	u.before = GameInfo{MapX: m.Game.MapX, MapY: m.Game.MapY, Seed: m.Game.Seed, Climate: m.Game.Climate, Date: m.Game.Date}
	return u.goOn(ctx, loads, have)
}

/* ---- the command ---- */

// restoreErrors are the reasons for the command line. The web interface has its own texts.
var restoreErrors = map[string]string{
	"bak_wrong_password": "the password does not fit",
	"bak_not_backup":     "this is not a backup of OpenTTDAdmin",
	"bak_damaged":        "the backup is damaged",
	"bak_busy":           "another backup or restore is running",
	"bak_space":          "there is not enough free space in " + backupState,
	"bak_newer":          "the backup is from a newer OpenTTDAdmin, update OpenTTDAdmin first",
	"bak_newer_game":     "the backup is from a newer OpenTTD, upgrade the game server first (backup, server)",
	"bak_no_admin":       "there is no administrator in the backup",
	"bak_unreadable":     "OpenTTD cannot read the game from the backup, nothing was changed",
	"bak_game":           "the running game could not be saved, nothing was changed",
	"bak_database":       "the current database could not be saved, nothing was changed",
	"bak_database_back":  "the database could not be restored and stays as it was",
	"bak_restore_back":   "the game server did not go on with the restored game, the previous state was returned",
	"bak_restore_broken": "the restore failed and the previous state could not be returned completely",
}

func restoreError(err error) error {
	code, detail := codeOf(err)
	if text := restoreErrors[code]; text != "" {
		return errors.New(strings.TrimSuffix(text+": "+detail, ": "))
	}
	return err
}

// runRestore is the command "restore FILE". As root it opens the file, starts itself again as the
// user of the game server and restarts the web interface at the end.
func runRestore(ctx context.Context, cfg *Config, args []string) error {
	usage := errors.New("usage: openttdadmin restore FILE [--yes] [--only app|game] [--password-file FILE]")
	file, yes, only, passwordFile := "", false, "", ""
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--yes":
			yes = true
		case (a == "--only" || a == "--password-file") && i+1 < len(args):
			i++
			if a == "--only" {
				only = args[i]
			} else {
				passwordFile = args[i]
			}
		case file == "" && !strings.HasPrefix(a, "-"):
			file = a
		default:
			return usage
		}
	}
	if file == "" || only != "" && only != "app" && only != "game" {
		return usage
	}
	if os.Getuid() == 0 {
		password, err := askPassword(passwordFile)
		if err != nil {
			return err
		}
		return restoreAsUser(ctx, cfg, file, password, yes, only)
	}
	child := os.Getenv("OPENTTDADMIN_RESTORE") == "1"
	if !child {
		return errors.New("run this as root")
	}
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	password := strings.TrimRight(line, "\r\n")
	db, err := openStore(ctx, cfg.DB)
	if err != nil {
		return err
	}
	hub := newHub()
	srv := &server{cfg: cfg, db: db, hub: hub, game: newGame(cfg.AdminAddr, cfg.adminPassword, hub)}
	b := &backups{srv: srv, dir: backupState}
	free, err := b.lock()
	if err != nil {
		return restoreError(err)
	}
	defer free()
	work, clean, err := b.workDir()
	if err != nil {
		return err
	}
	defer clean()
	local := filepath.Join(work, "backup.tar.gz.enc")
	if err := toFile(ctx, local, os.NewFile(3, file)); err != nil {
		return err
	}
	m, err := unpackBackup(ctx, local, filepath.Join(work, "look"), password)
	if err != nil {
		return restoreError(err)
	}
	fmt.Print(m.describe())
	if !yes {
		fmt.Println("\nNothing was changed. Run the command again with --yes to restore it.")
		return nil
	}
	os.RemoveAll(filepath.Join(work, "look"))
	run, stop := context.WithCancel(context.WithoutCancel(ctx))
	defer stop()
	go srv.game.run(run)
	for i := 0; i < 20 && !srv.game.connected(); i++ {
		time.Sleep(500 * time.Millisecond)
	}
	if err := b.restore(ctx, local, password, "root", only != "game", only != "app"); err != nil {
		return restoreError(err)
	}
	fmt.Println("\nThe backup was restored. What was here before is in " + b.beforeDir())
	return nil
}

func (m *manifest) describe() string {
	rows := 0
	for _, n := range m.Counts {
		rows += n
	}
	s := fmt.Sprintf("\nBackup:        %s\nMade:          %s on %s\nOpenTTDAdmin:  %s, %d administrators, %d rows\nOpenTTD:       %s, %d files\n",
		m.File, m.Made.Local().Format("2006-01-02 15:04:05 MST"), m.Host, m.Version, m.Counts["admins"], rows, m.OpenTTD, len(m.Files))
	if m.Game != nil {
		s += fmt.Sprintf("Game:          %s, %s, map %dx%d\n", m.Game.Server, m.Game.Date, m.Game.MapX, m.Game.MapY)
	}
	return s
}

func askPassword(file string) (string, error) {
	if file != "" {
		b, err := os.ReadFile(file)
		return strings.TrimRight(string(b), "\r\n"), err
	}
	tty := exec.Command("stty", "-echo")
	tty.Stdin = os.Stdin
	if tty.Run() == nil {
		fmt.Fprint(os.Stderr, "Password of the backup: ")
		defer func() {
			on := exec.Command("stty", "echo")
			on.Stdin = os.Stdin
			on.Run()
			fmt.Fprintln(os.Stderr)
		}()
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if line == "" && err != nil {
		return "", errors.New("no password was given")
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func restoreAsUser(ctx context.Context, cfg *Config, file, password string, yes bool, only string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	name, err := exec.CommandContext(ctx, "systemctl", "show", "-p", "User", "--value", "openttdadmin.service").Output()
	if err != nil {
		return err
	}
	who, err := user.Lookup(strings.TrimSpace(string(name)))
	if err != nil {
		return err
	}
	uid, _ := strconv.ParseUint(who.Uid, 10, 32)
	gid, _ := strconv.ParseUint(who.Gid, 10, 32)
	if uid == 0 {
		return errors.New("openttdadmin.service must not run as root")
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	args := []string{"--config", cfg.path, "restore", filepath.Base(file)}
	if yes {
		args = append(args, "--yes")
	}
	if only != "" {
		args = append(args, "--only", only)
	}
	c := exec.Command(self, args...)
	c.Dir, c.Stdin, c.Stdout, c.Stderr, c.ExtraFiles = "/", strings.NewReader(password+"\n"), os.Stdout, os.Stderr, []*os.File{f}
	c.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/tmp", "OPENTTDADMIN_RESTORE=1"}
	c.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}}
	if err := c.Run(); err != nil {
		return errors.New("the backup was not restored")
	}
	if yes {
		return exec.CommandContext(ctx, "systemctl", "restart", "openttdadmin.service").Run()
	}
	return nil
}

/* ---- instructions ---- */

// restoreGuide is RESTORE.md, which goes with every backup. It holds no secrets.
func restoreGuide(m *manifest) string {
	r := strings.NewReplacer("@FILE@", m.File, "@VERSION@", m.Version, "@OPENTTD@", m.OpenTTD, "@DIR@", m.Dir, "@SERVICE@", m.Service, "@USER@", m.User,
		"@HOST@", m.Host, "@MADE@", m.Made.Local().Format("2006-01-02 15:04 MST"), "@ITER@", strconv.Itoa(m.Iter), "@URL@", defaultUpdateURL)
	return r.Replace(restoreText)
}

const restoreText = "# Restoring the backup of @HOST@\n\n" +
	"File `@FILE@`, made @MADE@ by OpenTTDAdmin @VERSION@ with OpenTTD @OPENTTD@.\n\n" +
	"You need the password of the backups. Nobody can open the file without it.\n\n" +
	"**In it:** the database of OpenTTDAdmin (administrators, settings, passwords of companies, history), its configuration, " +
	"the configuration and the start script of the OpenTTD server, the running game, other saved games and add-ons.\n\n" +
	"**Not in it:** the programs themselves, the HTTPS certificate and its key, the settings of the firewall and the users of the system.\n\n" +
	"## 1. The server still works\n\n" +
	"Open the page *Backups* in OpenTTDAdmin and use *Restore from a file*, or *Backups there* at the place where the backups are.\n\n" +
	"## 2. A new server\n\n" +
	"All commands run as root on Enterprise Linux 9 (AlmaLinux, Rocky Linux, RHEL).\n\n" +
	"Open the backup in an empty directory. `openssl` asks for the password:\n\n" +
	"```bash\nopenssl enc -d -aes-256-cbc -pbkdf2 -iter @ITER@ -md sha256 -in @FILE@ | tar xz\n```\n\n" +
	"Install OpenTTD @OPENTTD@ and put its configuration and saved games back:\n\n" +
	"```bash\ndnf -y install tar xz\nuseradd -r -m -d /var/lib/@USER@ -s /sbin/nologin @USER@\nmkdir -p @DIR@\n" +
	"curl -L https://cdn.openttd.org/openttd-releases/@OPENTTD@/openttd-@OPENTTD@-linux-generic-amd64.tar.xz | tar xJ --strip-components=1 -C @DIR@\n" +
	"cp -a OpenTTDAdmin-backup/openttd/. @DIR@/\nchown -R @USER@:@USER@ @DIR@\ncp OpenTTDAdmin-backup/system/@SERVICE@ /etc/systemd/system/\n" +
	"systemctl daemon-reload\nsystemctl enable --now @SERVICE@\n```\n\n" +
	"Install OpenTTDAdmin @VERSION@ or newer. The installer asks a few questions, any administrator will do for now:\n\n" +
	"```bash\ncurl -LO @URL@/OpenTTDAdmin-@VERSION@.tar.gz\ntar xzf OpenTTDAdmin-@VERSION@.tar.gz\n./OpenTTDAdmin-@VERSION@/install\n```\n\n" +
	"Then restore the backup. The first command only shows what is in it:\n\n" +
	"```bash\n/opt/OpenTTDAdmin/bin/openttdadmin restore @FILE@\n```\n\n" +
	"```bash\n/opt/OpenTTDAdmin/bin/openttdadmin restore @FILE@ --yes\n```\n\n" +
	"Sign in with an administrator from the backup. Your own HTTPS certificate belongs to `/etc/OpenTTDAdmin/tls/server.crt` and `server.key`.\n\n" +
	"## Only one part\n\n" +
	"`--only app` restores OpenTTDAdmin, `--only game` the OpenTTD server.\n\n" +
	"## What a restore does\n\n" +
	"What is on the server is saved first, locked with the same password, into `/var/lib/OpenTTDAdmin/backup/before-restore`. " +
	"Configuration and saved games of the same names are replaced, other saved games stay. The start script and add-ons are put back only where they are missing. " +
	"The ports of the new server are kept.\n"
