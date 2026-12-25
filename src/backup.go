package main

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Backups of OpenTTDAdmin and of the OpenTTD server.
//
// A backup is one file: a tar.gz with the database, the configuration and the saved games, locked
// with a password in the format of "openssl enc -aes-256-cbc -pbkdf2 -iter 600000 -md sha256". It
// can be opened without this program. Nothing is ever written or sent unlocked. A backup goes to
// every target that is switched on, old ones are removed there by their number and age.

const (
	backupState = "/var/lib/OpenTTDAdmin/backup"
	backupIter  = 600000
	backupSlot  = "OpenTTDAdmin-backup" // the save made for a backup, it is removed afterwards
	backupLocal = "/var/backups/OpenTTDAdmin"
	spareSpace  = 512 << 20
	gameSave    = "openttd/save/autosave/exit.sav" // where the running game is in a backup
)

/* ---- secrets in the database ---- */

// sealer encrypts passwords and keys of the targets with a key that is not in the database.
type sealer struct{ aead cipher.AEAD }

const sealMark = "sealed1:"

func newSealer(key []byte) (*sealer, error) {
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	a, err := cipher.NewGCM(b)
	return &sealer{a}, err
}

// loadSealer reads the key of this server and creates it for the first time.
func loadSealer(dir string) (*sealer, []byte, error) {
	p := filepath.Join(dir, "secrets.key")
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		k := make([]byte, 32)
		rand.Read(k)
		tmp := p + ".new"
		if err = os.WriteFile(tmp, []byte(hex.EncodeToString(k)+"\n"), 0600); err != nil {
			return nil, nil, err
		}
		defer os.Remove(tmp)
		if err = os.Link(tmp, p); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, nil, err
		}
		b, err = os.ReadFile(p)
	}
	if err != nil {
		return nil, nil, err
	}
	k, err := hex.DecodeString(strings.TrimSpace(string(b)))
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", p, err)
	}
	s, err := newSealer(k)
	return s, k, err
}

func (s *sealer) seal(v string) string {
	if v == "" {
		return ""
	}
	n := make([]byte, s.aead.NonceSize())
	rand.Read(n)
	return sealMark + base64.StdEncoding.EncodeToString(s.aead.Seal(n, n, []byte(v), nil))
}

func (s *sealer) open(v string) (string, error) {
	if v == "" {
		return "", nil
	}
	t, ok := strings.CutPrefix(v, sealMark)
	b, err := base64.StdEncoding.DecodeString(t)
	if !ok || err != nil || len(b) < s.aead.NonceSize() {
		return "", updateFail("bak_sealed", nil)
	}
	p, err := s.aead.Open(nil, b[:s.aead.NonceSize()], b[s.aead.NonceSize():], nil)
	if err != nil {
		return "", updateFail("bak_sealed", nil)
	}
	return string(p), nil
}

/* ---- settings and targets ---- */

type backupSettings struct {
	Plan        checkPlan `json:"plan"`
	Keep        int       `json:"keep"`     // backups on every target
	KeepDays    int       `json:"keepDays"` // 0: only the number decides
	Verify      string    `json:"verify"`   // off, after or week
	Autosaves   bool      `json:"autosaves"`
	Password    string    `json:"password"`    // sealed
	OldPassword string    `json:"oldPassword"` // sealed, still opens older backups
}

func (s *store) backupSettings() *backupSettings {
	b := &backupSettings{Plan: checkPlan{Every: "off", Day: 0, Time: "04:15"}, Keep: 14, Verify: "week"}
	s.jsonOption("backup", b)
	return b
}

// target is a place where backups go.
type target struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	Enabled    bool   `json:"enabled"`
	Path       string `json:"path"`
	Host       string `json:"host,omitempty"`
	Port       int    `json:"port,omitempty"`
	User       string `json:"user,omitempty"`
	Pub        string `json:"pub,omitempty"`
	SSHCert    string `json:"sshCert,omitempty"`
	HostKey    string `json:"hostKey,omitempty"`
	Passive    bool   `json:"passive,omitempty"`
	Implicit   bool   `json:"implicit,omitempty"`
	TLSCheck   string `json:"tlsCheck,omitempty"` // system, ca, pin or none
	CA         string `json:"ca,omitempty"`
	Pin        string `json:"pin,omitempty"`
	ClientCert string `json:"clientCert,omitempty"`
	Share      string `json:"share,omitempty"`
	Domain     string `json:"domain,omitempty"`
	SMBEncrypt bool   `json:"smbEncrypt,omitempty"`

	// Sealed, never sent to the web interface.
	Password  string `json:"password,omitempty"`
	Key       string `json:"key,omitempty"`
	KeyPass   string `json:"keyPass,omitempty"`
	ClientKey string `json:"clientKey,omitempty"`

	Last *targetResult `json:"-"`
}

type targetResult struct {
	Time   time.Time `json:"time"`
	Size   int64     `json:"size,omitempty"`
	Error  string    `json:"error,omitempty"`
	Detail string    `json:"detail,omitempty"`
}

func (r *targetResult) fail(err error) { r.Error, r.Detail = codeOf(err) }

// codeOf splits an error into a code that the web interface translates and a detail.
func codeOf(err error) (code, detail string) {
	var u *updateError
	if errors.As(err, &u) {
		return u.code, strings.ToValidUTF8(u.detail, "")
	}
	return "internal", strings.ToValidUTF8(err.Error(), "")
}

var (
	backupPorts = map[string]int{"ftp": 21, "ftps": 21, "sftp": 22, "scp": 22, "smb": 445}
	hostForm    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.:_-]{0,252}$`)
	userForm    = regexp.MustCompile(`^[^\s:@/\\-][^\s:@/\\]{0,127}$`)
	pinForm     = regexp.MustCompile(`^[0-9a-f]{64}$`)
	scpPath     = regexp.MustCompile(`^[A-Za-z0-9._/+@%=,-]*$`)
	shareForm   = regexp.MustCompile(`^[^\\/:*?"<>|;\-][^\\/:*?"<>|;]{0,79}$`)
	domainForm  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	controls    = regexp.MustCompile(`[\x00-\x1f\x7f]`)
)

// check applies the rules that keep values from being read as options or commands by the
// programs and servers on the way.
func (t *target) check() error {
	bad := func(field string) error { return updateFail("bak_field", errors.New(field)) }
	if len(t.Name) == 0 || len(t.Name) > 80 || controls.MatchString(t.Name) {
		return bad("name")
	}
	up := slices.Contains(strings.FieldsFunc(t.Path, func(r rune) bool { return r == '/' || r == '\\' }), "..")
	if up || len(t.Path) > 400 || controls.MatchString(t.Path) {
		return bad("path")
	}
	if t.Kind == "folder" {
		if !strings.HasPrefix(t.Path, "/") || filepath.Clean(t.Path) == "/" {
			return bad("path")
		}
		return nil
	}
	if backupPorts[t.Kind] == 0 {
		return bad("kind")
	}
	if strings.ContainsAny(t.Path, `;"`) || strings.HasPrefix(t.Path, "-") {
		return bad("path")
	}
	if !hostForm.MatchString(t.Host) {
		return bad("host")
	}
	if t.Port < 1 || t.Port > 65535 {
		return bad("port")
	}
	if t.User != "" && !userForm.MatchString(t.User) || t.User == "" && (t.Kind == "sftp" || t.Kind == "scp") {
		return bad("user")
	}
	switch t.Kind {
	case "scp":
		if !scpPath.MatchString(t.Path) {
			return bad("path")
		}
	case "ftps":
		if t.TLSCheck == "ca" && !strings.Contains(t.CA, "-----BEGIN CERTIFICATE-----") {
			return bad("ca")
		}
		if t.TLSCheck == "pin" && !pinForm.MatchString(t.Pin) {
			return bad("pin")
		}
		if !slices.Contains([]string{"system", "ca", "pin", "none"}, t.TLSCheck) {
			return bad("tlsCheck")
		}
	case "smb":
		if strings.Contains(t.Path, "!") {
			return bad("path")
		}
		if !shareForm.MatchString(t.Share) || controls.MatchString(t.Share) {
			return bad("share")
		}
		if t.Domain != "" && !domainForm.MatchString(t.Domain) {
			return bad("domain")
		}
	}
	return nil
}

func (s *store) targets() ([]*target, error) {
	rows, err := s.db.Query(`SELECT data, last FROM backup_targets ORDER BY created, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*target{}
	for rows.Next() {
		var data string
		var last sql.NullString
		if err := rows.Scan(&data, &last); err != nil {
			return nil, err
		}
		t := &target{}
		if err := json.Unmarshal([]byte(data), t); err != nil {
			return nil, err
		}
		if last.Valid {
			t.Last = &targetResult{}
			json.Unmarshal([]byte(last.String), t.Last)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *store) target(id string) (*target, error) {
	all, err := s.targets()
	if err != nil {
		return nil, err
	}
	for _, t := range all {
		if t.ID == id {
			return t, nil
		}
	}
	return nil, updateFail("bak_no_target", nil)
}

func (s *store) saveTarget(t *target) error {
	b, err := json.Marshal(t)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO backup_targets (id, created, data) VALUES (?,?,?) ON DUPLICATE KEY UPDATE data=VALUES(data)`, t.ID, time.Now().UTC(), string(b))
	return err
}

func (s *store) targetResult(id string, r *targetResult) {
	b, _ := json.Marshal(r)
	if _, err := s.db.Exec(`UPDATE backup_targets SET last=? WHERE id=?`, string(b), id); err != nil {
		log.Printf("backup: %v", err)
	}
}

/* ---- the list of backups and of their checks ---- */

type runTarget struct {
	Name    string   `json:"name"`
	Error   string   `json:"error,omitempty"`
	Detail  string   `json:"detail,omitempty"`
	Old     string   `json:"old,omitempty"` // why old backups could not be removed
	Seconds int      `json:"seconds"`
	Removed []string `json:"removed,omitempty"`
}

type backupRun struct {
	ID      int64       `json:"id"`
	Time    time.Time   `json:"time"`
	By      string      `json:"by"`
	Planned bool        `json:"planned,omitempty"`
	File    string      `json:"file,omitempty"`
	Size    int64       `json:"size,omitempty"`
	Game    string      `json:"game,omitempty"` // date in the saved game
	Error   string      `json:"error,omitempty"`
	Detail  string      `json:"detail,omitempty"`
	Targets []runTarget `json:"targets,omitempty"`
}

func (r *backupRun) ok() bool {
	return r.Error == "" && !slices.ContainsFunc(r.Targets, func(t runTarget) bool { return t.Error != "" })
}

type backupCheck struct {
	What   string `json:"what"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

type backupTrial struct {
	ID     int64         `json:"id"`
	Time   time.Time     `json:"time"`
	By     string        `json:"by"`
	File   string        `json:"file"`
	Target string        `json:"target"`
	OK     bool          `json:"ok"`
	Checks []backupCheck `json:"checks"`
}

func (s *store) addBackupLog(kind string, v any) error {
	b, err := json.Marshal(v)
	if err == nil {
		_, err = s.db.Exec(`INSERT INTO backup_log (time, kind, data) VALUES (?,?,?)`, time.Now().UTC(), kind, string(b))
	}
	if err == nil {
		_, err = s.db.Exec(`DELETE FROM backup_log WHERE kind=? AND id <= (SELECT * FROM (SELECT id FROM backup_log WHERE kind=? ORDER BY id DESC LIMIT 1 OFFSET 100) old)`, kind, kind)
	}
	return err
}

// backupLog reads the newest entries, set gives each one its number.
func backupLog[T any](s *store, kind string, limit int, set func(*T, int64)) ([]T, error) {
	rows, err := s.db.Query(`SELECT id, data FROM backup_log WHERE kind=? ORDER BY id DESC LIMIT ?`, kind, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		var id int64
		var data string
		if err := rows.Scan(&id, &data); err != nil {
			return nil, err
		}
		var v T
		if err := json.Unmarshal([]byte(data), &v); err != nil {
			return nil, err
		}
		set(&v, id)
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *store) backupRuns(n int) ([]backupRun, error) {
	return backupLog(s, "run", n, func(r *backupRun, id int64) { r.ID = id })
}

func (s *store) backupTrials(n int) ([]backupTrial, error) {
	return backupLog(s, "check", n, func(r *backupTrial, id int64) { r.ID = id })
}

/* ---- one work at a time ---- */

type backupJob struct {
	ID      int64  `json:"id"`
	Kind    string `json:"kind"` // run, make, fetch, check or restore
	Running bool   `json:"running"`
	Step    string `json:"step"`
	What    string `json:"what,omitempty"`
	Done    int    `json:"done"`
	Whole   int    `json:"whole"`
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
	Detail  string `json:"detail,omitempty"`
	File    string `json:"file,omitempty"`  // name of a finished file
	Token   string `json:"token,omitempty"` // and the key to download it
	Restart bool   `json:"restart,omitempty"`
}

type backups struct {
	srv *server
	dir string

	mu  sync.Mutex
	job backupJob
}

func (b *backups) status() backupJob {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.job
}

// step reports progress. Steps are counted from 1.
func (b *backups) step(done, whole int, step, what string) {
	b.mu.Lock()
	b.job.Done, b.job.Whole, b.job.Step, b.job.What = done, whole, step, what
	b.mu.Unlock()
	log.Printf("backup: %s %s", step, what)
}

// lock makes sure that only one process works with backups.
func (b *backups) lock() (func(), error) {
	f, err := os.OpenFile(filepath.Join(b.dir, "lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		f.Close()
		return nil, updateFail("bak_busy", nil)
	}
	return func() { f.Close() }, nil
}

// start runs a work in the background. The web interface asks for its status.
func (b *backups) start(kind string, work func(ctx context.Context) error) error {
	unlock, err := b.lock()
	if err != nil {
		return err
	}
	b.mu.Lock()
	b.job = backupJob{ID: time.Now().UnixMilli(), Kind: kind, Running: true}
	b.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Hour)
		defer cancel()
		err := work(ctx)
		unlock()
		b.mu.Lock()
		b.job.Running, b.job.OK = false, err == nil
		if err != nil {
			b.job.Error, b.job.Detail = codeOf(err)
			log.Printf("backup: %v", err)
		}
		restart := b.job.Restart
		b.mu.Unlock()
		b.srv.hub.broadcast("backups", nil)
		if restart && b.srv.quit != nil {
			time.Sleep(3 * time.Second) // the web interface sees the result first
			b.srv.quit()
		}
	}()
	return nil
}

// workDir gives an empty private directory.
func (b *backups) workDir() (string, func(), error) {
	d, err := os.MkdirTemp(b.dir, "work-")
	return d, func() { os.RemoveAll(d) }, err
}

func freeSpace(dir string) int64 {
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) != nil {
		return 1 << 62
	}
	return int64(st.Bavail) * int64(st.Bsize)
}

func (b *backups) passwords() (now, old string, err error) {
	sl, _, err := loadSealer(b.dir)
	if err != nil {
		return "", "", err
	}
	set := b.srv.db.backupSettings()
	if now, err = sl.open(set.Password); err != nil {
		return "", "", err
	}
	old, _ = sl.open(set.OldPassword)
	return now, old, nil
}

/* ---- locking ---- */

func backupCipher(password string, salt []byte) (cipher.Block, []byte, error) {
	k, err := pbkdf2.Key(sha256.New, password, salt, backupIter, 48)
	if err != nil {
		return nil, nil, err
	}
	c, err := aes.NewCipher(k[:32])
	return c, k[32:], err
}

// lockWriter writes the format of openssl enc.
type lockWriter struct {
	w    io.Writer
	mode cipher.BlockMode
	rest []byte
}

func newLockWriter(w io.Writer, password string) (*lockWriter, error) {
	if password == "" {
		return nil, updateFail("bak_no_password", nil)
	}
	salt := make([]byte, 8)
	rand.Read(salt)
	c, iv, err := backupCipher(password, salt)
	if err != nil {
		return nil, err
	}
	_, err = w.Write(append([]byte("Salted__"), salt...))
	return &lockWriter{w: w, mode: cipher.NewCBCEncrypter(c, iv)}, err
}

func (l *lockWriter) Write(p []byte) (int, error) {
	l.rest = append(l.rest, p...)
	n := len(l.rest) / aes.BlockSize * aes.BlockSize
	l.mode.CryptBlocks(l.rest[:n], l.rest[:n])
	if _, err := l.w.Write(l.rest[:n]); err != nil {
		return 0, err
	}
	l.rest = append(l.rest[:0], l.rest[n:]...)
	return len(p), nil
}

func (l *lockWriter) Close() error {
	pad := aes.BlockSize - len(l.rest)
	for range pad {
		l.rest = append(l.rest, byte(pad))
	}
	l.mode.CryptBlocks(l.rest, l.rest)
	_, err := l.w.Write(l.rest)
	return err
}

type unlockReader struct {
	r    io.Reader
	mode cipher.BlockMode
	buf  []byte // encrypted input
	out  []byte // plain text ready to be read
	hold []byte // the last block, it may be the padding
	end  error  // what comes after out, nil when there is more to read
}

func (u *unlockReader) Read(p []byte) (int, error) {
	for len(u.out) == 0 {
		if u.end != nil {
			return 0, u.end
		}
		n, err := io.ReadFull(u.r, u.buf)
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return 0, err
		}
		last := err != nil
		cut := n % aes.BlockSize
		n -= cut
		plain := append(u.hold, u.buf[:n]...)
		u.mode.CryptBlocks(plain[len(u.hold):], plain[len(u.hold):])
		if last {
			// What is there comes first, so that a cut file is not taken for a wrong password.
			u.out, u.end = plain, io.ErrUnexpectedEOF
			if cut == 0 && len(plain) > 0 {
				if pad := int(plain[len(plain)-1]); pad >= 1 && pad <= aes.BlockSize && pad <= len(plain) {
					u.out, u.end = plain[:len(plain)-pad], io.EOF
				}
			}
			continue
		}
		if len(plain) == 0 {
			continue
		}
		u.out = plain[:len(plain)-aes.BlockSize]
		u.hold = slices.Clone(plain[len(plain)-aes.BlockSize:])
	}
	n := copy(p, u.out)
	u.out = u.out[n:]
	return n, nil
}

// unlock opens a file with the first password that fits.
func unlock(f *os.File, passwords ...string) (io.Reader, error) {
	head := make([]byte, 16)
	if _, err := f.ReadAt(head, 0); err != nil || string(head[:8]) != "Salted__" {
		return nil, updateFail("bak_not_backup", nil)
	}
	for _, p := range passwords {
		if p == "" {
			continue
		}
		c, iv, err := backupCipher(p, head[8:])
		if err != nil {
			return nil, err
		}
		first := make([]byte, aes.BlockSize)
		if _, err := f.ReadAt(first, 16); err != nil {
			return nil, updateFail("bak_damaged", err)
		}
		cipher.NewCBCDecrypter(c, iv).CryptBlocks(first, first)
		if first[0] != 0x1f || first[1] != 0x8b || first[2] != 8 { // not gzip
			continue
		}
		if _, err := f.Seek(16, io.SeekStart); err != nil {
			return nil, err
		}
		return &unlockReader{r: f, mode: cipher.NewCBCDecrypter(c, iv), buf: make([]byte, 256<<10)}, nil
	}
	return nil, updateFail("bak_wrong_password", nil)
}

/* ---- making a backup ---- */

type backupFile struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type savedGame struct {
	Server  string `json:"server"`
	MapX    int    `json:"mapX"`
	MapY    int    `json:"mapY"`
	Seed    uint32 `json:"seed"`
	Climate int    `json:"climate"`
	Date    string `json:"date"`
}

type manifest struct {
	App     string                `json:"app"`
	Version string                `json:"version"`
	Schema  int                   `json:"schema"`
	Made    time.Time             `json:"made"`
	Host    string                `json:"host"`
	OpenTTD string                `json:"openttd"`
	Dir     string                `json:"openttdDir"`
	Service string                `json:"openttdService"`
	User    string                `json:"user"`
	File    string                `json:"file"`
	Iter    int                   `json:"iter"`
	Save    bool                  `json:"save"` // the last state of the game is in it
	Game    *savedGame            `json:"game,omitempty"`
	Counts  map[string]int        `json:"counts"`
	Skipped []string              `json:"skipped,omitempty"`
	Files   map[string]backupFile `json:"files"`
}

var (
	notInName  = regexp.MustCompile(`[^A-Za-z0-9_.]+`)
	backupName = regexp.MustCompile(`^OpenTTDAdmin-backup-([A-Za-z0-9_.-]+)-(\d{8}-\d{6})\.tar\.gz\.enc$`)
)

func backupHost() string {
	n, _ := os.Hostname()
	n = strings.Trim(notInName.ReplaceAllString(n, "_"), "_.")
	if n == "" {
		n = "server"
	}
	if len(n) > 40 { // the mark keeps two long names apart
		s := sha256.Sum256([]byte(n))
		n = n[:31] + "_" + hex.EncodeToString(s[:4])
	}
	return n
}

func backupTime(name string) (host string, t time.Time) {
	m := backupName.FindStringSubmatch(name)
	if m == nil {
		return "", time.Time{}
	}
	t, _ = time.ParseInLocation("20060102-150405", m[2], time.Local)
	return m[1], t
}

func (b *backups) manifest(ctx context.Context) *manifest {
	c := b.srv.cfg
	user, _ := exec.CommandContext(ctx, "systemctl", "show", "-p", "User", "--value", c.Service).Output()
	v, _ := programVersion(ctx, filepath.Join(c.OpenTTDDir, "openttd"))
	now, host := time.Now(), backupHost()
	return &manifest{App: "OpenTTDAdmin", Version: version, Schema: len(migrations), Made: now.UTC(), Host: host, OpenTTD: v, Dir: c.OpenTTDDir,
		Service: c.Service, User: strings.TrimSpace(string(user)), File: "OpenTTDAdmin-backup-" + host + "-" + now.Format("20060102-150405") + ".tar.gz.enc",
		Iter: backupIter, Files: map[string]backupFile{}}
}

// packer writes the archive and remembers what is in it.
type packer struct {
	ctx context.Context
	t   *tar.Writer
	m   *manifest
	tmp string
}

func (p *packer) add(name string, mode fs.FileMode, at time.Time, size int64, in io.Reader) error {
	h := &tar.Header{Name: "OpenTTDAdmin-backup/" + name, Mode: int64(mode.Perm()), Size: size, ModTime: at, Typeflag: tar.TypeReg, Format: tar.FormatPAX}
	if err := p.t.WriteHeader(h); err != nil {
		return err
	}
	sum := sha256.New()
	if n, err := io.Copy(io.MultiWriter(p.t, sum), io.LimitReader(ctxReader{p.ctx, in}, size)); err != nil {
		return err
	} else if n != size {
		return io.ErrUnexpectedEOF
	}
	p.m.Files[name] = backupFile{hex.EncodeToString(sum.Sum(nil)), size}
	return nil
}

func (p *packer) bytes(name string, b []byte) error {
	return p.add(name, 0600, time.Now(), int64(len(b)), strings.NewReader(string(b)))
}

// file adds a file as it is at one moment. The game may write to it meanwhile, so it is copied first.
func (p *packer) file(name, from string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return err
	}
	if err := toFile(p.ctx, p.tmp, in); err != nil {
		return err
	}
	c, err := os.Open(p.tmp)
	if err != nil {
		return err
	}
	defer c.Close()
	if strings.HasSuffix(strings.ToLower(name), ".sav") && !completeSave(p.tmp) {
		p.m.Skipped = append(p.m.Skipped, name)
		return nil
	}
	n, err := c.Stat()
	if err != nil {
		return err
	}
	return p.add(name, fi.Mode(), fi.ModTime(), n.Size(), c)
}

// optional adds a file that a backup can do without.
func (p *packer) optional(name, from string) error {
	f, err := os.Open(from)
	if err != nil {
		log.Printf("backup: left out: %v", err)
		p.m.Skipped = append(p.m.Skipped, name)
		return nil
	}
	f.Close()
	return p.file(name, from)
}

// addons are the directories of a game server with content that a saved game may need.
var addons = []string{"newgrf", "content_download", "ai", "game", "scenario"}

type gameFile struct {
	name string // in the backup
	path string
	size int64
	must bool
}

// gameFiles lists the configuration, the start script, the saved games and the add-ons.
func (b *backups) gameFiles(autosaves bool) ([]gameFile, error) {
	dir, out := b.srv.cfg.OpenTTDDir, []gameFile{}
	es, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range es {
		n := e.Name()
		if fi, err := os.Stat(filepath.Join(dir, n)); err == nil && fi.Mode().IsRegular() && (strings.HasSuffix(n, ".cfg") || strings.HasSuffix(n, ".sh")) {
			out = append(out, gameFile{"openttd/" + n, filepath.Join(dir, n), fi.Size(), strings.HasSuffix(n, ".cfg")})
		}
	}
	for _, auto := range []bool{false, true} {
		if auto && !autosaves {
			continue
		}
		es, err := os.ReadDir(b.srv.saveDir(auto))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		for _, e := range es {
			n := e.Name()
			p := filepath.Join(b.srv.saveDir(auto), n)
			fi, err := os.Stat(p)
			if err != nil || !fi.Mode().IsRegular() || !strings.HasSuffix(strings.ToLower(n), ".sav") || slices.Contains([]string{loadSlot + ".sav", mapSlot + ".sav", backupSlot + ".sav", exportSlot + ".sav", modsSlot + ".sav"}, n) {
				continue
			}
			name := "openttd/save/" + n
			if auto {
				name = "openttd/save/autosave/" + n
			}
			if name != gameSave {
				out = append(out, gameFile{name, p, fi.Size(), false})
			}
		}
	}
	for _, a := range addons {
		root := filepath.Join(dir, a)
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return nil
			}
			rel, _ := filepath.Rel(dir, p)
			if fi, err := d.Info(); err == nil {
				out = append(out, gameFile{"openttd/" + filepath.ToSlash(rel), p, fi.Size(), false})
			}
			return nil
		})
	}
	return out, nil
}

// newestSave finds the last state of a game that is not running.
func (b *backups) newestSave() string {
	type save struct {
		path string
		at   time.Time
	}
	all := []save{}
	for _, auto := range []bool{false, true} {
		list, _ := filepath.Glob(filepath.Join(b.srv.saveDir(auto), "*.sav"))
		for _, p := range list {
			all = append(all, save{p, modTime(p)})
		}
	}
	slices.SortFunc(all, func(x, y save) int { return y.at.Compare(x.at) })
	for _, s := range all {
		if completeSave(s.path) {
			return s.path
		}
	}
	return ""
}

// build makes a backup in the directory to. Everything goes through the lock in one pass, no
// unlocked archive ever touches the disk.
func (b *backups) build(ctx context.Context, to, password string, autosaves bool, step func(n int, name string)) (*manifest, string, error) {
	if password == "" {
		return nil, "", updateFail("bak_no_password", nil)
	}
	m := b.manifest(ctx)
	work, clean, err := b.workDir()
	if err != nil {
		return nil, "", err
	}
	defer clean()

	step(1, "game")
	last := ""
	if g := b.srv.game.snapshot().Game; g.Connected {
		// Settings changed in the running game are otherwise written only when it ends.
		if _, err := b.srv.game.rcon(ctx, "saveconfig"); err != nil {
			return nil, "", updateFail("bak_game", err)
		}
		p, err := b.srv.saveAs(ctx, backupSlot)
		if err != nil {
			return nil, "", updateFail("bak_game", err)
		}
		last = p
		defer os.Remove(p)
		if n := b.srv.game.snapshot().Game; n.Connected {
			g = n
		}
		m.Game = &savedGame{g.Server, g.MapX, g.MapY, g.Seed, g.Climate, g.Date}
	} else {
		last = b.newestSave()
	}

	step(2, "database")
	dump := filepath.Join(work, "database")
	if m.Counts, err = b.srv.db.dump(ctx, b.srv.cfg.DB, dump); err != nil {
		return nil, "", updateFail("bak_database", err)
	}

	step(3, "pack")
	files, err := b.gameFiles(autosaves)
	if err != nil {
		return nil, "", err
	}
	need := int64(spareSpace)
	for _, f := range files {
		need += f.size
	}
	for _, p := range []string{dump, last} {
		if fi, err := os.Stat(p); err == nil {
			need += 2 * fi.Size()
		}
	}
	if freeSpace(to) < need {
		return nil, "", updateFail("bak_space", nil)
	}
	name := filepath.Join(to, m.File)
	f, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, "", err
	}
	done := false
	defer func() {
		f.Close()
		if !done {
			os.Remove(name)
		}
	}()
	buffer := bufio.NewWriterSize(f, 1<<20)
	l, err := newLockWriter(buffer, password)
	if err != nil {
		return nil, "", err
	}
	z, _ := gzip.NewWriterLevel(l, gzip.BestSpeed)
	p := &packer{ctx, tar.NewWriter(z), m, filepath.Join(work, "file")}
	if err := p.pack(b, dump, last, files); err != nil {
		return nil, "", err
	}
	for _, end := range []func() error{p.t.Close, z.Close, l.Close, buffer.Flush, f.Sync, f.Close} {
		if err := end(); err != nil {
			return nil, "", err
		}
	}
	done = true
	return m, name, nil
}

func (p *packer) pack(b *backups, dump, last string, files []gameFile) error {
	// The instructions are the first file, so that they are quickly at hand.
	if err := p.bytes("RESTORE.md", []byte(restoreGuide(p.m))); err != nil {
		return err
	}
	if err := p.file("database.json.gz", dump); err != nil {
		return err
	}
	_, key, err := loadSealer(b.dir)
	if err != nil {
		return err
	}
	if err := p.bytes("secrets.key", []byte(hex.EncodeToString(key)+"\n")); err != nil {
		return err
	}
	if err := p.file("config.json", b.srv.cfg.path); err != nil {
		return err
	}
	// Only to look at when the server has to be built again.
	unit, _ := exec.CommandContext(p.ctx, "systemctl", "show", "-p", "FragmentPath", "--value", b.srv.cfg.Service).Output()
	for _, s := range []string{strings.TrimSpace(string(unit)), "/etc/OpenTTDAdmin/install.conf"} {
		if s != "" {
			if err := p.optional("system/"+filepath.Base(s), s); err != nil {
				return err
			}
		}
	}
	for _, f := range files {
		add := p.optional
		if f.must {
			add = p.file
		}
		err := add(f.name, f.path)
		if errors.Is(err, os.ErrNotExist) && !f.must { // removed meanwhile, such as an old autosave
			continue
		}
		if err != nil {
			return fmt.Errorf("%s: %w", f.name, err)
		}
	}
	if last != "" {
		if err := p.file(gameSave, last); err != nil {
			return err
		}
		_, p.m.Save = p.m.Files[gameSave]
	}
	if p.m.Game != nil && !p.m.Save {
		return updateFail("bak_game", nil)
	}
	j, err := json.MarshalIndent(p.m, "", " ")
	if err != nil {
		return err
	}
	return p.bytes("manifest.json", j)
}

/* ---- sending ---- */

func sumFile(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func guideName(file string) string { return strings.TrimSuffix(file, ".tar.gz.enc") + "-RESTORE.md" }

// companions are the open files beside a backup.
func companions(file string) []string { return []string{file + ".sha256", guideName(file)} }

// run makes a backup and sends it to the targets, to all that are switched on when ids is empty.
func (b *backups) run(ctx context.Context, by string, planned bool, ids []string) (r *backupRun, err error) {
	r = &backupRun{Time: time.Now().UTC(), By: by, Planned: planned}
	db := b.srv.db
	defer func() {
		if err != nil {
			r.Error, r.Detail = codeOf(err)
		}
		if e := db.addBackupLog("run", r); e != nil {
			log.Printf("backup: %v", e)
		}
		action, detail := "backup", r.File
		if !r.ok() {
			action = "backup_failed"
			if err == nil {
				err = updateFail("bak_not_everywhere", nil)
			}
		}
		if e := db.addAudit(by, action, detail); e != nil {
			log.Printf("audit: %v", e)
		}
	}()
	all, err := db.targets()
	if err != nil {
		return r, err
	}
	to := []*target{}
	for _, t := range all {
		if t.Enabled && len(ids) == 0 || slices.Contains(ids, t.ID) {
			to = append(to, t)
		}
	}
	if len(to) == 0 {
		return r, updateFail("bak_nowhere", nil)
	}
	password, _, err := b.passwords()
	if err != nil {
		return r, err
	}
	sl, _, err := loadSealer(b.dir)
	if err != nil {
		return r, err
	}
	work, clean, err := b.workDir()
	if err != nil {
		return r, err
	}
	defer clean()
	set, whole := db.backupSettings(), 3+len(to)
	m, file, err := b.build(ctx, work, password, set.Autosaves, func(n int, name string) { b.step(n, whole, name, "") })
	if err != nil {
		return r, err
	}
	fi, err := os.Stat(file)
	if err != nil {
		return r, err
	}
	r.File, r.Size = m.File, fi.Size()
	if m.Game != nil {
		r.Game = m.Game.Date
	}
	sum, err := sumFile(file)
	if err != nil {
		return r, err
	}
	side := map[string]string{m.File + ".sha256": sum + "  " + m.File + "\n", guideName(m.File): restoreGuide(m)}
	for n, text := range side {
		if err := os.WriteFile(filepath.Join(work, n), []byte(text), 0600); err != nil {
			return r, err
		}
	}
	for i, t := range to {
		b.step(4+i, whole, "send", t.Name)
		began := time.Now()
		x := runTarget{Name: t.Name}
		res := &targetResult{Time: began.UTC(), Size: r.Size}
		if err := b.send(ctx, t, sl, work, r, set, &x); err != nil {
			res.fail(err)
			x.Error, x.Detail = res.Error, res.Detail
			log.Printf("backup to %s: %v", t.Name, err)
		}
		x.Seconds = int(time.Since(began).Seconds())
		db.targetResult(t.ID, res)
		r.Targets = append(r.Targets, x)
	}
	return r, nil
}

func (b *backups) send(ctx context.Context, t *target, sl *sealer, work string, r *backupRun, set *backupSettings, x *runTarget) error {
	tr, err := newTransport(t, sl)
	if err != nil {
		return err
	}
	defer tr.close()
	if err := tr.open(ctx); err != nil {
		return err
	}
	for _, n := range append([]string{r.File}, companions(r.File)...) {
		if err := tr.put(ctx, filepath.Join(work, n), n); err != nil {
			return err
		}
	}
	list, err := tr.list(ctx)
	if err != nil {
		return err
	}
	if !slices.Contains(list, remoteFile{r.File, r.Size}) {
		return updateFail("bak_not_there", nil)
	}
	// The backup is safe, old ones can go. A failure here does not make the backup a bad one.
	for _, n := range outdated(list, r.File, set.Keep, set.KeepDays, time.Now()) {
		if err := tr.remove(ctx, n); err != nil {
			x.Old = err.Error()
			break
		}
		x.Removed = append(x.Removed, n)
		for _, c := range companions(n) {
			if slices.ContainsFunc(list, func(f remoteFile) bool { return f.Name == c }) {
				tr.remove(ctx, c)
			}
		}
	}
	return nil
}

// outdated chooses the backups of this server to be removed. The one just sent and the newest one
// always stay, and so does everything that is not a backup of this server.
func outdated(list []remoteFile, sent string, keep, days int, now time.Time) []string {
	type old struct {
		name string
		at   time.Time
	}
	mine := []old{}
	for _, f := range list {
		host, at := backupTime(f.Name)
		if host != backupHost() {
			continue
		}
		if at.After(now.Add(24 * time.Hour)) { // the clock was wrong
			at = time.Time{}
		}
		mine = append(mine, old{f.Name, at})
	}
	slices.SortFunc(mine, func(x, y old) int { return y.at.Compare(x.at) })
	out := []string{}
	for i, f := range mine {
		if i > 0 && f.name != sent && (i >= keep || days > 0 && now.Sub(f.at) > time.Duration(days)*24*time.Hour) {
			out = append(out, f.name)
		}
	}
	return out
}

/* ---- the plan ---- */

func (b *backups) watch(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	b.tidy(true)
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		b.tidy(false)
		if b.srv.updates.status(version).running() || b.srv.gameUpdates.status("").running() {
			continue // the game or this service is about to restart
		}
		if kind, err := b.due(time.Now()); err != nil {
			log.Printf("backup plan: %v", err)
		} else if kind == "run" {
			b.start("run", b.planned)
		} else if kind == "check" {
			b.start("check", func(ctx context.Context) error { return b.try(ctx, planName, "", "") })
		}
	}
}

const planName = "plan"

func (b *backups) planned(ctx context.Context) error {
	_, err := b.run(ctx, planName, true, nil)
	b.srv.hub.broadcast("backups", nil)
	if err == nil && b.srv.db.backupSettings().Verify == "after" {
		return b.try(ctx, planName, "", "")
	}
	return err
}

// due decides whether a planned backup or check is needed now. A backup that was interrupted, for
// example by a restart, left no record and is made again, at most three times.
func (b *backups) due(now time.Time) (string, error) {
	db := b.srv.db
	set := db.backupSettings()
	if set.Plan.Every == "off" {
		return "", nil
	}
	runs, err := db.backupRuns(100)
	if err != nil {
		return "", err
	}
	at := set.Plan.last(now)
	done := slices.ContainsFunc(runs, func(r backupRun) bool { return r.Planned && !r.Time.Before(at) })
	if at.After(set.Plan.Since) && !done {
		var tries struct {
			At time.Time
			N  int
		}
		db.jsonOption("backup_tries", &tries)
		if !tries.At.Equal(at) {
			tries.At, tries.N = at, 0
		}
		if tries.N >= 3 {
			return "", nil
		}
		tries.N++
		return "run", db.setJSONOption("backup_tries", tries)
	}
	if set.Verify == "week" && slices.ContainsFunc(runs, func(r backupRun) bool { return r.ok() }) {
		trials, err := db.backupTrials(1)
		if err != nil {
			return "", err
		}
		if len(trials) == 0 || now.Sub(trials[0].Time) > 7*24*time.Hour-time.Hour {
			return "check", nil
		}
	}
	return "", nil
}

// next returns the time of the next planned backup.
func (p *checkPlan) next(now time.Time) *time.Time {
	c, err := time.Parse("15:04", p.Time)
	if err != nil || p.Every != "day" && p.Every != "week" {
		return nil
	}
	for i := 0; ; i++ {
		t := time.Date(now.Year(), now.Month(), now.Day()+i, c.Hour(), c.Minute(), 0, 0, now.Location())
		if t.After(now) && (p.Every == "day" || int(t.Weekday()) == p.Day) {
			return &t
		}
	}
}

// problem reports whether the last backup or the last check went wrong.
func (b *backups) problem() bool {
	if r, err := b.srv.db.backupRuns(1); err == nil && len(r) > 0 && !r[0].ok() {
		return true
	}
	c, err := b.srv.db.backupTrials(1)
	return err == nil && len(c) > 0 && !c[0].OK
}

func (b *backups) files() string { return filepath.Join(b.dir, "files") }

// tidy removes files prepared for a download or a restore an hour ago, and what an interrupted
// work has left behind.
func (b *backups) tidy(start bool) {
	if start {
		if free, err := b.lock(); err == nil {
			left, _ := filepath.Glob(filepath.Join(b.dir, "work-*"))
			for _, p := range left {
				os.RemoveAll(p)
			}
			os.Remove(filepath.Join(b.srv.saveDir(false), backupSlot+".sav"))
			free()
		}
	}
	es, _ := os.ReadDir(b.files())
	for _, e := range es {
		p := filepath.Join(b.files(), e.Name())
		if time.Since(modTime(p)) > time.Hour && b.status().Token != e.Name() || time.Since(modTime(p)) > 12*time.Hour {
			os.RemoveAll(p)
		}
	}
}

var tokenForm = regexp.MustCompile(`^[0-9a-f]{32}$`)

// newFile gives a place for a file that waits for a download or a restore.
func (b *backups) newFile() (token, dir string, err error) {
	r := make([]byte, 16)
	rand.Read(r)
	token = hex.EncodeToString(r)
	dir = filepath.Join(b.files(), token)
	return token, dir, os.MkdirAll(dir, 0700)
}

func (b *backups) file(token string) (string, error) {
	if tokenForm.MatchString(token) {
		if es, err := os.ReadDir(filepath.Join(b.files(), token)); err == nil && len(es) == 1 {
			return filepath.Join(b.files(), token, es[0].Name()), nil
		}
	}
	return "", updateFail("bak_file_gone", nil)
}

/* ---- trying a backup without restoring it ---- */

// fetch gets a backup from a target, the newest one of this server without a name.
func (b *backups) fetch(ctx context.Context, id, name, to string) (*target, string, error) {
	db := b.srv.db
	var t *target
	var err error
	if id != "" {
		if t, err = db.target(id); err != nil {
			return nil, "", err
		}
	} else {
		all, err := db.targets()
		if err != nil {
			return nil, "", err
		}
		i := slices.IndexFunc(all, func(t *target) bool { return t.Enabled })
		if i < 0 {
			return nil, "", updateFail("bak_nowhere", nil)
		}
		t = all[i]
	}
	sl, _, err := loadSealer(b.dir)
	if err != nil {
		return t, "", err
	}
	tr, err := newTransport(t, sl)
	if err != nil {
		return t, "", err
	}
	defer tr.close()
	if err := tr.open(ctx); err != nil {
		return t, "", err
	}
	list, err := tr.list(ctx)
	if err != nil {
		return t, "", err
	}
	var best remoteFile
	var at time.Time
	for _, f := range list {
		host, made := backupTime(f.Name)
		if name != "" && f.Name == name && host != "" || name == "" && host == backupHost() && made.After(at) {
			best, at = f, made
		}
	}
	if best.Name == "" {
		return t, "", updateFail("bak_none_there", nil)
	}
	if freeSpace(to) < best.Size+spareSpace {
		return t, best.Name, updateFail("bak_space", nil)
	}
	p := filepath.Join(to, best.Name)
	if err := tr.get(ctx, best.Name, p); err != nil {
		return t, best.Name, err
	}
	if fi, err := os.Stat(p); err != nil || fi.Size() != best.Size {
		return t, best.Name, updateFail("bak_transfer", io.ErrUnexpectedEOF)
	}
	return t, best.Name, nil
}

// try fetches a backup and checks everything that a restore needs. Nothing is changed.
func (b *backups) try(ctx context.Context, by, id, name string) error {
	r := &backupTrial{Time: time.Now().UTC(), By: by, File: name}
	work, clean, err := b.workDir()
	if err != nil {
		return err
	}
	defer clean()
	b.step(1, 3, "fetch", "")
	t, file, err := b.fetch(ctx, id, name, work)
	if t != nil {
		r.Target = t.Name
	}
	if file != "" {
		r.File = file
	}
	if err != nil {
		code, detail := codeOf(err)
		r.Checks = []backupCheck{{"fetch", false, code + " " + detail}}
	} else {
		b.step(2, 3, "check", file)
		r.Checks = b.checks(ctx, filepath.Join(work, file), work)
	}
	r.OK = !slices.ContainsFunc(r.Checks, func(c backupCheck) bool { return !c.OK })
	b.step(3, 3, "done", "")
	if e := b.srv.db.addBackupLog("check", r); e != nil {
		return e
	}
	action := "backup_checked"
	if !r.OK {
		action = "backup_check_failed"
	}
	if e := b.srv.db.addAudit(by, action, r.File); e != nil {
		return e
	}
	if !r.OK {
		return updateFail("bak_check", nil)
	}
	return nil
}

func (b *backups) checks(ctx context.Context, file, work string) []backupCheck {
	out := []backupCheck{}
	add := func(what string, err error, detail string) bool {
		if err != nil {
			_, detail = codeOf(err)
			detail = strings.TrimSpace(err.Error())
		}
		out = append(out, backupCheck{what, err == nil, detail})
		return err == nil
	}
	now, old, err := b.passwords()
	if !add("password", err, "") {
		return out
	}
	in := filepath.Join(work, "in")
	m, err := unpackBackup(ctx, file, in, now, old)
	if err != nil {
		add("files", err, "")
		return out
	}
	add("files", nil, strconv.Itoa(len(m.Files)))
	d, err := readDump(filepath.Join(in, "database.json.gz"), nil)
	if add("database", err, "") {
		rows := 0
		for _, n := range d.counts {
			rows += n
		}
		out[len(out)-1].Detail = fmt.Sprintf("%d / %d", len(d.counts), rows)
		if err = nil; !maps.Equal(d.counts, m.Counts) {
			err = errors.New("the numbers of rows differ")
		}
		add("rows", err, "")
		if err = nil; d.admins == 0 {
			err = errors.New("none")
		}
		add("admin", err, strconv.Itoa(d.admins))
		n, err := d.secrets(filepath.Join(in, "secrets.key"))
		add("secrets", err, strconv.Itoa(n))
	}
	_, err = loadConfig(filepath.Join(in, "config.json"))
	add("config", err, "")
	if err = nil; !fileExists(filepath.Join(in, "openttd", "openttd.cfg")) {
		err = errors.New("openttd.cfg")
	}
	add("game_config", err, "")
	if !m.Save {
		add("save", errors.New("none"), "")
		return out
	}
	date := ""
	if m.Game != nil {
		date = m.Game.Date
	}
	add("save", b.readable(ctx, filepath.Join(in, gameSave), work), date)
	return out
}

func fileExists(p string) bool { fi, err := os.Stat(p); return err == nil && fi.Mode().IsRegular() }

// readable asks the installed game whether it can read a saved game.
func (b *backups) readable(ctx context.Context, save, work string) error {
	if !completeSave(save) {
		return errors.New("the saved game is damaged")
	}
	c, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(c, filepath.Join(b.srv.cfg.OpenTTDDir, "openttd"), "-X", "-c", filepath.Join(work, "check.cfg"), "-q", save)
	cmd.Dir, cmd.Env = b.srv.cfg.OpenTTDDir, append(os.Environ(), "HOME="+work)
	if o, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(o[:min(len(o), 500)])))
	}
	return nil
}
