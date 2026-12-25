package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

const (
	maxTargets = 20
	maxUpload  = 8 << 30
)

func backupFail(w http.ResponseWriter, err error) {
	var u *updateError
	if !errors.As(err, &u) {
		oops(w, err)
		return
	}
	status := http.StatusBadRequest
	if u.code == "bak_busy" {
		status = http.StatusConflict
	}
	failDetail(w, status, u.code, strings.ToValidUTF8(u.detail, ""))
}

// certText describes a certificate for the web interface.
type certText struct {
	Subject string    `json:"subject"`
	Until   time.Time `json:"until"`
}

func certInfo(text string) *certText {
	b, _ := pem.Decode([]byte(text))
	if b == nil {
		return nil
	}
	c, err := x509.ParseCertificate(b.Bytes)
	if err != nil {
		return nil
	}
	return &certText{c.Subject.String(), c.NotAfter}
}

// targetView is a target without its secrets.
type targetView struct {
	target
	HasPassword  bool          `json:"hasPassword"`
	HasKey       bool          `json:"hasKey"`
	HasClientKey bool          `json:"hasClientKey"`
	Print        string        `json:"hostKeyPrint,omitempty"`
	CAInfo       *certText     `json:"caInfo,omitempty"`
	CertInfo     *certText     `json:"clientCertInfo,omitempty"`
	Result       *targetResult `json:"last"`
}

func (t *target) view() targetView {
	v := targetView{target: *t, HasPassword: t.Password != "", HasKey: t.Key != "", HasClientKey: t.ClientKey != "", CAInfo: certInfo(t.CA), CertInfo: certInfo(t.ClientCert), Result: t.Last}
	v.Password, v.Key, v.KeyPass, v.ClientKey = "", "", "", ""
	if k, err := parseHostKey(t.HostKey); err == nil {
		v.Print = hostKeyText(k)
	}
	return v
}

func (s *server) getBackups(w http.ResponseWriter, r *http.Request, _ *Admin) {
	db, set := s.db, s.db.backupSettings()
	all, err := db.targets()
	if err != nil {
		oops(w, err)
		return
	}
	views := []targetView{}
	for _, t := range all {
		views = append(views, t.view())
	}
	runs, err := db.backupRuns(40)
	if err != nil {
		oops(w, err)
		return
	}
	trials, err := db.backupTrials(8)
	if err != nil {
		oops(w, err)
		return
	}
	_, err = exec.LookPath("smbclient")
	has, zone := set.Password != "", ""
	set.Password, set.OldPassword = "", ""
	zone, _ = time.Now().Zone()
	reply(w, map[string]any{
		"targets": views, "runs": runs, "trials": trials, "job": s.backups.status(), "settings": set, "hasPassword": has,
		"next": set.Plan.next(time.Now()), "now": time.Now().Format("15:04"), "zone": zone, "host": backupHost(), "smb": err == nil,
		"folder": backupLocal, "before": s.backups.beforeDir(), "ports": backupPorts, "problem": s.backups.problem(),
	})
}

type targetInput struct {
	target
	NewPassword *string `json:"newPassword"` // nil keeps the saved one
}

// merge takes what was entered over the saved target. Keys and certificates have their own actions.
func (s *server) merge(id string, in *targetInput) (*target, error) {
	t := &target{Enabled: true}
	if id != "" {
		var err error
		if t, err = s.db.target(id); err != nil {
			return nil, err
		}
	}
	if in == nil {
		if id == "" {
			return nil, updateFail("bad_request", nil)
		}
		return t, nil
	}
	moved := id != "" && (in.Kind != t.Kind || !strings.EqualFold(in.Host, t.Host) || in.Port != t.Port)
	if moved && t.Password != "" && in.NewPassword == nil {
		// Otherwise the saved password could be sent to any server that is entered here.
		return nil, updateFail("bak_password_again", nil)
	}
	n := in.target
	n.ID, n.Last, n.Pub, n.Key, n.KeyPass, n.HostKey, n.ClientCert, n.ClientKey, n.Password = t.ID, t.Last, t.Pub, t.Key, t.KeyPass, t.HostKey, t.ClientCert, t.ClientKey, t.Password
	if moved {
		n.HostKey = ""
	}
	n.Name, n.Host, n.User, n.Path = strings.TrimSpace(n.Name), strings.TrimSpace(n.Host), strings.TrimSpace(n.User), strings.TrimSpace(n.Path)
	n.Pin = strings.ToLower(strings.NewReplacer(":", "", " ", "").Replace(n.Pin))
	n.SSHCert, n.CA = strings.TrimSpace(n.SSHCert), strings.TrimSpace(n.CA)
	if n.SSHCert != "" {
		if k, err := parseHostKey(n.SSHCert); err != nil {
			return nil, updateFail("bak_field", errors.New("sshCert"))
		} else if _, ok := k.(*ssh.Certificate); !ok {
			return nil, updateFail("bak_field", errors.New("sshCert"))
		}
	}
	if n.CA != "" && certInfo(n.CA) == nil {
		return nil, updateFail("bak_field", errors.New("ca"))
	}
	if n.Name == "" {
		n.Name = n.Host + n.Path
	}
	if in.NewPassword != nil {
		if p := *in.NewPassword; len(p) > 512 || controls.MatchString(p) {
			return nil, updateFail("bak_field", errors.New("password"))
		}
		sl, _, err := loadSealer(s.backups.dir)
		if err != nil {
			return nil, err
		}
		n.Password = sl.seal(*in.NewPassword)
	}
	return &n, n.check()
}

func (s *server) saveTarget(id string, in *targetInput) (*target, error) {
	t, err := s.merge(id, in)
	if err != nil {
		return nil, err
	}
	if t.ID == "" {
		all, err := s.db.targets()
		if err != nil {
			return nil, err
		}
		if len(all) >= maxTargets {
			return nil, updateFail("bak_many", nil)
		}
		b := make([]byte, 6)
		rand.Read(b)
		t.ID = hex.EncodeToString(b)
	}
	return t, s.db.saveTarget(t)
}

// tryTarget signs in, writes a small file, finds it in the list and removes it again.
func (s *server) tryTarget(ctx context.Context, t *target) map[string]any {
	began, steps := time.Now(), []string{}
	out := map[string]any{}
	if (t.Kind == "sftp" || t.Kind == "scp") && t.HostKey == "" {
		k, err := scanHostKey(ctx, t.Host, t.Port)
		if err != nil {
			out["error"], out["detail"] = codeOf(err)
			return out
		}
		out["hostKey"] = hostKeyText(k)
		return out
	}
	err := func() error {
		sl, _, err := loadSealer(s.backups.dir)
		if err != nil {
			return err
		}
		tr, err := newTransport(t, sl)
		if err != nil {
			return err
		}
		defer tr.close()
		if f, ok := tr.(*ftpClient); ok && t.Kind == "ftps" {
			defer func() {
				if f.seen != nil {
					out["pin"], out["cert"] = fingerprint(f.seen.Raw), certText{f.seen.Subject.String(), f.seen.NotAfter}
				}
			}()
		}
		if err := tr.open(ctx); err != nil {
			return err
		}
		steps = append(steps, "open")
		b := make([]byte, 4)
		rand.Read(b)
		name := "OpenTTDAdmin-test-" + hex.EncodeToString(b) + ".txt"
		work, clean, err := s.backups.workDir()
		if err != nil {
			return err
		}
		defer clean()
		local, text := filepath.Join(work, name), "OpenTTDAdmin tries this place. The file is removed at once.\n"
		if err := os.WriteFile(local, []byte(text), 0600); err != nil {
			return err
		}
		if err := tr.put(ctx, local, name); err != nil {
			return err
		}
		steps = append(steps, "write")
		list, err := tr.list(ctx)
		if err != nil {
			return err
		}
		if !slices.Contains(list, remoteFile{name, int64(len(text))}) {
			return updateFail("bak_not_there", nil)
		}
		steps = append(steps, "list")
		if err := tr.get(ctx, name, local+".back"); err != nil {
			return err
		}
		if back, err := os.ReadFile(local + ".back"); err != nil || string(back) != text {
			return updateFail("bak_transfer", io.ErrUnexpectedEOF)
		}
		steps = append(steps, "read")
		if err := tr.remove(ctx, name); err != nil {
			return err
		}
		steps = append(steps, "remove")
		return nil
	}()
	out["steps"], out["seconds"], out["ok"] = steps, int(time.Since(began).Seconds()), err == nil
	if err != nil {
		out["error"], out["detail"] = codeOf(err)
	}
	return out
}

func opensslText(ctx context.Context, password string, in string, args ...string) (string, error) {
	c := exec.CommandContext(ctx, "openssl", args...)
	r, w, err := os.Pipe()
	if err != nil {
		return "", err
	}
	defer r.Close()
	c.ExtraFiles, c.Stdin = []*os.File{r}, strings.NewReader(in)
	w.WriteString(password + "\n") // it fits into the pipe
	w.Close()
	b, err := c.Output()
	return string(b), err
}

var certBlock = regexp.MustCompile(`(?s)-----BEGIN CERTIFICATE-----.+?-----END CERTIFICATE-----`)
var keyBlock = regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.+?-----END [A-Z ]*PRIVATE KEY-----`)

// clientCert reads a certificate with its key, PEM in any order or PFX in base64.
func clientCert(ctx context.Context, text, password string) (cert, key string, err error) {
	bad := func(err error) (string, string, error) { return "", "", updateFail("bak_client_cert", err) }
	if !strings.Contains(text, "-----BEGIN") {
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(text))
		if err != nil {
			return bad(nil)
		}
		for _, more := range [][]string{nil, {"-legacy"}} {
			if text, err = opensslText(ctx, password, string(raw), append([]string{"pkcs12", "-nodes", "-passin", "fd:3"}, more...)...); err == nil {
				break
			}
		}
		if err != nil {
			return bad(errors.New("PFX"))
		}
	}
	key = keyBlock.FindString(text) + "\n"
	cert = strings.Join(certBlock.FindAllString(text, -1), "\n") + "\n"
	if strings.Contains(key, "ENCRYPTED") {
		if key, err = opensslText(ctx, password, key, "pkey", "-passin", "fd:3"); err != nil {
			return bad(nil)
		}
	}
	if _, err := tls.X509KeyPair([]byte(cert), []byte(key)); err != nil {
		return bad(err)
	}
	return cert, key, nil
}

func newClientCert(host string) (cert, key string, err error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", err
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	t := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "OpenTTDAdmin-" + host}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(5, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, t, t, &k.PublicKey, k)
	if err != nil {
		return "", "", err
	}
	kb, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		return "", "", err
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb})), nil
}

func newSSHKey(host string) (private, public string, err error) {
	_, k, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	b, err := ssh.MarshalPrivateKey(k, "OpenTTDAdmin@"+host)
	if err != nil {
		return "", "", err
	}
	s, err := ssh.NewSignerFromKey(k)
	if err != nil {
		return "", "", err
	}
	return string(pem.EncodeToMemory(b)), publicText(s, host), nil
}

func publicText(s ssh.Signer, host string) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(s.PublicKey()))) + " OpenTTDAdmin@" + host
}

type backupRequest struct {
	Action, ID, Name, Text, Password, Token, Only string
	IDs                                           []string
	Target                                        *targetInput
	Settings                                      *backupSettings
	Entry                                         int64
	App, Game                                     bool
}

func (s *server) postBackups(w http.ResponseWriter, r *http.Request, a *Admin) {
	var in backupRequest
	if !sameOrigin(r) {
		fail(w, http.StatusForbidden, "bad_origin")
		return
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "bad_request")
		return
	}
	out, err := s.backupAction(r.Context(), a, &in)
	if err != nil {
		backupFail(w, err)
		return
	}
	if out == nil {
		out = map[string]bool{"ok": true}
	}
	reply(w, out)
}

func (s *server) backupAction(ctx context.Context, a *Admin, in *backupRequest) (any, error) {
	b, db := &s.backups, s.db
	bad := updateFail("bad_request", nil)
	// change saves new values of one target.
	change := func(action string, f func(t *target, sl *sealer) error) (any, error) {
		t, err := db.target(in.ID)
		if err != nil {
			return nil, err
		}
		sl, _, err := loadSealer(b.dir)
		if err != nil {
			return nil, err
		}
		if err := f(t, sl); err != nil {
			return nil, err
		}
		if err := db.saveTarget(t); err != nil {
			return nil, err
		}
		s.log(a, action, "%s", t.Name)
		return t.view(), nil
	}
	switch in.Action {
	case "job":
		return b.status(), nil
	case "settings":
		n := in.Settings
		if n == nil || !n.Plan.valid() || n.Keep < 1 || n.Keep > 1000 || n.KeepDays < 0 || n.KeepDays > 3650 || !slices.Contains([]string{"off", "after", "week"}, n.Verify) {
			return nil, bad
		}
		set := db.backupSettings()
		n.Password, n.OldPassword = set.Password, set.OldPassword
		if p := n.Plan; p.Every != set.Plan.Every || p.Day != set.Plan.Day || p.Time != set.Plan.Time {
			n.Plan.Since = time.Now()
		} else {
			n.Plan.Since = set.Plan.Since
		}
		s.log(a, "backup_settings", "%s %s", n.Plan.Every, n.Plan.Time)
		return nil, db.setJSONOption("backup", n)
	case "password":
		if len(in.Password) < 10 || len(in.Password) > 200 || controls.MatchString(in.Password) {
			return nil, updateFail("bak_password_short", nil)
		}
		sl, _, err := loadSealer(b.dir)
		if err != nil {
			return nil, err
		}
		set := db.backupSettings()
		set.OldPassword, set.Password = set.Password, sl.seal(in.Password)
		s.log(a, "backup_password", "")
		return nil, db.setJSONOption("backup", set)
	case "save":
		if in.Target == nil {
			return nil, bad
		}
		t, err := s.saveTarget(in.ID, in.Target)
		if err != nil {
			return nil, err
		}
		s.log(a, "backup_target", "%s", t.Name)
		return t.view(), nil
	case "switch":
		return change("backup_target", func(t *target, _ *sealer) error { t.Enabled = !t.Enabled; return nil })
	case "delete":
		t, err := db.target(in.ID)
		if err != nil {
			return nil, err
		}
		if _, err := db.db.Exec(`DELETE FROM backup_targets WHERE id=?`, t.ID); err != nil {
			return nil, err
		}
		s.log(a, "backup_target_delete", "%s", t.Name)
		return nil, nil
	case "try":
		t, err := s.merge(in.ID, in.Target)
		if err != nil {
			return nil, err
		}
		c, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		return s.tryTarget(c, t), nil
	case "host_trust":
		return change("backup_host_trust", func(t *target, _ *sealer) error {
			k, err := scanHostKey(ctx, t.Host, t.Port)
			if err != nil {
				return err
			}
			if hostKeyText(k) != in.Text { // only what the server shows now
				return updateFail("bak_host_key", errors.New(hostKeyText(k)))
			}
			t.HostKey = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))
			return nil
		})
	case "host_forget":
		return change("backup_target", func(t *target, _ *sealer) error { t.HostKey = ""; return nil })
	case "key_new":
		return change("backup_key", func(t *target, sl *sealer) error {
			k, pub, err := newSSHKey(backupHost())
			t.Key, t.Pub, t.KeyPass, t.SSHCert = sl.seal(k), pub, "", ""
			return err
		})
	case "key_own":
		return change("backup_key", func(t *target, sl *sealer) error {
			text := strings.TrimSpace(strings.ReplaceAll(in.Text, "\r\n", "\n")) + "\n"
			k, err := readKey(text, in.Password)
			if err != nil {
				return err
			}
			t.Key, t.Pub, t.KeyPass, t.SSHCert = sl.seal(text), publicText(k, backupHost()), sl.seal(in.Password), ""
			return nil
		})
	case "key_get":
		t, err := db.target(in.ID)
		if err != nil {
			return nil, err
		}
		sl, _, err := loadSealer(b.dir)
		if err != nil {
			return nil, err
		}
		k, err := sl.open(t.Key)
		if err != nil {
			return nil, err
		}
		s.log(a, "backup_key_download", "%s", t.Name)
		return map[string]string{"text": k}, nil
	case "key_forget":
		return change("backup_key", func(t *target, _ *sealer) error { t.Key, t.Pub, t.KeyPass, t.SSHCert = "", "", "", ""; return nil })
	case "cert_new", "cert_own":
		return change("backup_key", func(t *target, sl *sealer) error {
			c, k, err := "", "", error(nil)
			if in.Action == "cert_new" {
				c, k, err = newClientCert(backupHost())
			} else {
				c, k, err = clientCert(ctx, in.Text, in.Password)
			}
			t.ClientCert, t.ClientKey = c, sl.seal(k)
			return err
		})
	case "cert_forget":
		return change("backup_key", func(t *target, _ *sealer) error { t.ClientCert, t.ClientKey = "", ""; return nil })
	case "pin":
		return change("backup_target", func(t *target, _ *sealer) error { t.Pin, t.TLSCheck = in.Text, "pin"; return t.check() })
	case "list":
		return s.listBackups(ctx, in.ID)
	case "remove":
		if h, _ := backupTime(in.Name); h == "" {
			return nil, bad
		}
		s.log(a, "backup_delete", "%s", in.Name)
		return nil, s.withTarget(ctx, in.ID, func(ctx context.Context, tr transport) error {
			list, err := tr.list(ctx)
			if err != nil {
				return err
			}
			if err := tr.remove(ctx, in.Name); err != nil {
				return err
			}
			for _, c := range companions(in.Name) {
				if slices.ContainsFunc(list, func(f remoteFile) bool { return f.Name == c }) {
					tr.remove(ctx, c)
				}
			}
			return nil
		})
	case "guide":
		m := b.manifest(ctx)
		return map[string]string{"text": restoreGuide(m), "name": "RESTORE-" + m.Host + ".md"}, nil
	case "forget":
		kind := map[string]string{"runs": "run", "trials": "check"}[in.Name]
		if kind == "" {
			return nil, bad
		}
		if in.Entry != 0 {
			_, err := db.db.Exec(`DELETE FROM backup_log WHERE kind=? AND id=?`, kind, in.Entry)
			return nil, err
		}
		s.log(a, "backup_clear", "")
		_, err := db.db.Exec(`DELETE FROM backup_log WHERE kind=?`, kind)
		return nil, err
	case "run":
		return nil, b.start("run", func(ctx context.Context) error {
			_, err := b.run(ctx, a.Name, false, in.IDs)
			if err == nil && db.backupSettings().Verify == "after" && len(in.IDs) == 0 {
				return b.try(ctx, a.Name, "", "")
			}
			return err
		})
	case "check":
		return nil, b.start("check", func(ctx context.Context) error { return b.try(ctx, a.Name, in.ID, in.Name) })
	case "make":
		password, _, err := b.passwords()
		if err != nil {
			return nil, err
		}
		if password == "" {
			return nil, updateFail("bak_no_password", nil)
		}
		return nil, b.start("make", func(ctx context.Context) error {
			return b.offer(a, func(dir string) (string, error) {
				m, _, err := b.build(ctx, dir, password, db.backupSettings().Autosaves, func(n int, name string) { b.step(n, 3, name, "") })
				if err != nil {
					return "", err
				}
				return m.File, nil
			})
		})
	case "fetch":
		return nil, b.start("fetch", func(ctx context.Context) error {
			return b.offer(a, func(dir string) (string, error) {
				b.step(1, 1, "fetch", in.Name)
				_, name, err := b.fetch(ctx, in.ID, in.Name, dir)
				return name, err
			})
		})
	case "look":
		p, err := b.file(in.Token)
		if err != nil {
			return nil, err
		}
		return b.look(ctx, p, in.Password)
	case "restore":
		if !in.App && !in.Game {
			return nil, bad
		}
		if s.updates.status(version).running() || s.gameUpdates.status("").running() {
			return nil, updateFail("update_busy", nil)
		}
		src := ""
		if in.Token != "" {
			var err error
			if src, err = b.file(in.Token); err != nil {
				return nil, err
			}
		} else if h, _ := backupTime(in.Name); h == "" {
			return nil, bad
		}
		return nil, b.start("restore", func(ctx context.Context) error {
			if src == "" {
				b.step(1, 5, "fetch", in.Name)
				work, clean, err := b.workDir()
				if err != nil {
					return err
				}
				defer clean()
				if _, _, err := b.fetch(ctx, in.ID, in.Name, work); err != nil {
					return err
				}
				src = filepath.Join(work, in.Name)
			}
			return b.restore(ctx, src, in.Password, a.Name, in.App, in.Game)
		})
	}
	return nil, bad
}

// offer prepares a file that the browser then downloads.
func (b *backups) offer(a *Admin, get func(dir string) (string, error)) error {
	token, dir, err := b.newFile()
	if err != nil {
		return err
	}
	name, err := get(dir)
	if err != nil {
		os.RemoveAll(dir)
		return err
	}
	b.srv.log(a, "backup_download", "%s", name)
	b.mu.Lock()
	b.job.File, b.job.Token = name, token
	b.mu.Unlock()
	return nil
}

// look opens a backup only to show what is in it.
func (b *backups) look(ctx context.Context, file, password string) (any, error) {
	now, old, err := b.passwords()
	if err != nil {
		return nil, err
	}
	work, clean, err := b.workDir()
	if err != nil {
		return nil, err
	}
	defer clean()
	m, err := unpackBackup(ctx, file, filepath.Join(work, "in"), password, now, old)
	if err != nil {
		return nil, err
	}
	return map[string]any{"version": m.Version, "openttd": m.OpenTTD, "made": m.Made, "host": m.Host, "admins": m.Counts["admins"], "files": len(m.Files), "save": m.Save, "game": m.Game}, nil
}

func (s *server) withTarget(ctx context.Context, id string, use func(context.Context, transport) error) error {
	t, err := s.db.target(id)
	if err != nil {
		return err
	}
	sl, _, err := loadSealer(s.backups.dir)
	if err != nil {
		return err
	}
	tr, err := newTransport(t, sl)
	if err != nil {
		return err
	}
	defer tr.close()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if err := tr.open(ctx); err != nil {
		return err
	}
	return use(ctx, tr)
}

type backupThere struct {
	Name string    `json:"name"`
	Host string    `json:"host"`
	Mine bool      `json:"mine"`
	Time time.Time `json:"time"`
	Size int64     `json:"size"`
}

func (s *server) listBackups(ctx context.Context, id string) (any, error) {
	out := []backupThere{}
	err := s.withTarget(ctx, id, func(ctx context.Context, tr transport) error {
		list, err := tr.list(ctx)
		for _, f := range list {
			if h, at := backupTime(f.Name); h != "" {
				out = append(out, backupThere{f.Name, h, h == backupHost(), at, f.Size})
			}
		}
		return err
	})
	slices.SortFunc(out, func(x, y backupThere) int { return y.Time.Compare(x.Time) })
	return out, err
}

func (s *server) uploadBackup(w http.ResponseWriter, r *http.Request, a *Admin) {
	if !sameOrigin(r) {
		fail(w, http.StatusForbidden, "bad_origin")
		return
	}
	b := &s.backups
	if r.ContentLength > maxUpload || freeSpace(b.dir) < r.ContentLength+spareSpace {
		fail(w, http.StatusBadRequest, "bak_space")
		return
	}
	token, dir, err := b.newFile()
	if err != nil {
		oops(w, err)
		return
	}
	p := filepath.Join(dir, "backup.tar.gz.enc")
	body := http.MaxBytesReader(w, r.Body, maxUpload)
	head := make([]byte, 16)
	if _, err = io.ReadFull(body, head); err != nil || string(head[:8]) != "Salted__" {
		err = updateFail("bak_not_backup", nil)
	} else {
		err = toFile(r.Context(), p, io.MultiReader(strings.NewReader(string(head)), body))
	}
	if err != nil {
		os.RemoveAll(dir)
		backupFail(w, err)
		return
	}
	reply(w, map[string]string{"token": token})
}

func (s *server) downloadBackup(w http.ResponseWriter, r *http.Request, _ *Admin) {
	p, err := s.backups.file(r.URL.Query().Get("token"))
	if err != nil {
		backupFail(w, err)
		return
	}
	f, err := os.Open(p)
	if err != nil {
		oops(w, err)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		oops(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filepath.Base(p)))
	http.ServeContent(w, r, "", fi.ModTime(), f)
}
