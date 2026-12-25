package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type tarEntry struct {
	name, text string
	kind       byte
}

// testBackup writes a locked backup, change can spoil its manifest.
func testBackup(t *testing.T, password string, entries []tarEntry, change func(m *manifest)) string {
	t.Helper()
	m := &manifest{App: "OpenTTDAdmin", Files: map[string]backupFile{}}
	for _, e := range entries {
		s := sha256.Sum256([]byte(e.text))
		m.Files[e.name] = backupFile{hex.EncodeToString(s[:]), int64(len(e.text))}
	}
	if change != nil {
		change(m)
	}
	j, _ := json.Marshal(m)
	p := filepath.Join(t.TempDir(), "x.tar.gz.enc")
	f, _ := os.Create(p)
	defer f.Close()
	l, err := newLockWriter(f, password)
	if err != nil {
		t.Fatal(err)
	}
	z := gzip.NewWriter(l)
	w := tar.NewWriter(z)
	for _, e := range append(slices.Clone(entries), tarEntry{name: "manifest.json", text: string(j)}) {
		h := &tar.Header{Name: "OpenTTDAdmin-backup/" + e.name, Size: int64(len(e.text)), Mode: 0600, Typeflag: tar.TypeReg}
		if e.kind != 0 {
			h.Typeflag, h.Linkname, h.Size = e.kind, "/etc/passwd", 0
			e.text = ""
		}
		w.WriteHeader(h)
		w.Write([]byte(e.text))
	}
	w.Close()
	z.Close()
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	return p
}

func codeName(err error) string {
	if err == nil {
		return ""
	}
	c, _ := codeOf(err)
	return c
}

func TestLockIsOpenssl(t *testing.T) {
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("no openssl")
	}
	for _, n := range []int{0, 1, 15, 16, 17, 300000, 1<<20 + 5} {
		want := bytes.Repeat([]byte("Ab3\n"), n/4+1)[:n]
		var b bytes.Buffer
		l, _ := newLockWriter(&b, "correct horse")
		for p := want; len(p) > 0; { // uneven pieces
			k := min(len(p), 4099)
			l.Write(p[:k])
			p = p[k:]
		}
		l.Close()
		args := []string{"enc", "-aes-256-cbc", "-pbkdf2", "-iter", "600000", "-md", "sha256", "-pass", "pass:correct horse"}
		c := exec.Command("openssl", append(args, "-d")...)
		c.Stdin = &b
		if got, err := c.Output(); err != nil || !bytes.Equal(got, want) {
			t.Fatalf("openssl cannot open %d bytes: %v", n, err)
		}
	}
}

func TestUnpackBackup(t *testing.T) {
	ctx := context.Background()
	good := []tarEntry{{name: "config.json", text: "{}"}, {name: "openttd/save/a.sav", text: strings.Repeat("x", 700000)}}
	p := testBackup(t, "right password", good, nil)
	open := func(p string, pw ...string) error {
		_, err := unpackBackup(ctx, p, filepath.Join(t.TempDir(), "in"), pw...)
		return err
	}
	if err := open(p, "", "other", "right password"); err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"wrong", "Right password", "right password "} {
		if c := codeName(open(p, w)); c != "bak_wrong_password" {
			t.Fatal(c)
		}
	}
	raw, _ := os.ReadFile(p)
	spoil := func(b []byte) string {
		n := filepath.Join(t.TempDir(), "bad")
		os.WriteFile(n, b, 0600)
		return n
	}
	flipped := slices.Clone(raw)
	flipped[len(raw)/2] ^= 1
	for name, c := range map[string]struct{ path, want string }{
		"flipped":   {spoil(flipped), "bak_damaged"},
		"short":     {spoil(raw[:len(raw)-32]), "bak_damaged"},
		"not ours":  {spoil([]byte("hello, this is not a backup at all")), "bak_not_backup"},
		"up":        {testBackup(t, "right password", []tarEntry{{name: "../evil", text: "x"}}, nil), "bak_damaged"},
		"up inside": {testBackup(t, "right password", []tarEntry{{name: "a/../../evil", text: "x"}}, nil), "bak_damaged"},
		"absolute":  {testBackup(t, "right password", []tarEntry{{name: "/etc/evil", text: "x"}}, nil), "bak_damaged"},
		"link":      {testBackup(t, "right password", []tarEntry{{name: "l", kind: tar.TypeSymlink}}, nil), "bak_damaged"},
		"twice":     {testBackup(t, "right password", []tarEntry{{name: "a", text: "x"}, {name: "a", text: "x"}}, nil), "bak_damaged"},
		"unlisted":  {testBackup(t, "right password", good, func(m *manifest) { delete(m.Files, "config.json") }), "bak_damaged"},
		"missing":   {testBackup(t, "right password", good, func(m *manifest) { m.Files["b"] = backupFile{} }), "bak_damaged"},
		"changed":   {testBackup(t, "right password", good, func(m *manifest) { m.Files["config.json"] = backupFile{"00", 2} }), "bak_damaged"},
	} {
		if got := codeName(open(c.path, "right password")); got != c.want {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestOutdated(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.Local)
	name := func(host string, at time.Time) string {
		return "OpenTTDAdmin-backup-" + host + "-" + at.Format("20060102-150405") + ".tar.gz.enc"
	}
	me, day := backupHost(), 24*time.Hour
	list := []remoteFile{{Name: "notes.txt"}, {Name: name("other", now.Add(-900*day))}, {Name: name(me, now.Add(900*day))}}
	all := []string{}
	for i := range 6 {
		n := name(me, now.Add(-time.Duration(i)*10*day))
		all = append(all, n)
		list = append(list, remoteFile{Name: n}, remoteFile{Name: n + ".sha256"})
	}
	future := name(me, now.Add(900*day))
	if got := outdated(list, all[0], 4, 0, now); !slices.Equal(got, []string{all[4], all[5], future}) {
		t.Error(got)
	}
	if got := outdated(list, all[0], 100, 25, now); !slices.Equal(got, []string{all[3], all[4], all[5], future}) {
		t.Error(got)
	}
	if got := outdated(list, all[5], 1, 1, now); slices.Contains(got, all[0]) || slices.Contains(got, all[5]) {
		t.Error("the newest or the sent backup would be removed", got)
	}
}

func TestTargetCheck(t *testing.T) {
	ok := target{Name: "x", Kind: "sftp", Host: "nas.example", Port: 22, User: "bob", Path: "backups/ottd"}
	for name, change := range map[string]func(*target){
		"option host": func(t *target) { t.Host = "-oProxyCommand=x" }, "option user": func(t *target) { t.User = "-l" }, "no user": func(t *target) { t.User = "" },
		"up": func(t *target) { t.Path = "a/../../b" }, "newline": func(t *target) { t.Path = "a\nDELE b" }, "port": func(t *target) { t.Port = 0 }, "kind": func(t *target) { t.Kind = "x" },
		"shell": func(t *target) { t.Kind, t.Path = "scp", "a'$(id)" }, "smb command": func(t *target) { t.Kind, t.Share, t.Path = "smb", "s", `a"; !id` },
		"smb share": func(t *target) { t.Kind, t.Share = "smb", "a/b" }, "smb shell": func(t *target) { t.Kind, t.Share, t.Path = "smb", "s", "!id" },
		"folder": func(t *target) { t.Kind, t.Path = "folder", "relative" }, "root": func(t *target) { t.Kind, t.Path = "folder", "/" }, "pin": func(t *target) { t.Kind, t.TLSCheck, t.Pin = "ftps", "pin", "12" },
	} {
		x := ok
		if x.check() != nil {
			t.Fatal("a good one is refused")
		}
		if change(&x); codeName(x.check()) != "bak_field" {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestSealer(t *testing.T) {
	d := t.TempDir()
	a, _, err := loadSealer(d)
	if err != nil {
		t.Fatal(err)
	}
	v := a.seal("tajné heslo")
	b, _, _ := loadSealer(d)
	if p, err := b.open(v); err != nil || p != "tajné heslo" {
		t.Fatal(p, err)
	}
	c, _, _ := loadSealer(t.TempDir())
	if _, err := c.open(v); codeName(err) != "bak_sealed" {
		t.Fatal("another key opened it")
	}
	if sealedText.FindString(`{"password":"`+v+`"}`) != v {
		t.Fatal("a sealed value is not found in a text")
	}
}

func TestFolder(t *testing.T) {
	ctx, dir := context.Background(), filepath.Join(t.TempDir(), "a", "b")
	src := filepath.Join(t.TempDir(), "src")
	os.WriteFile(src, []byte("data"), 0600)
	f := &folder{dir}
	if err := errors.Join(f.open(ctx), f.put(ctx, src, "one"), f.put(ctx, src, "one"), f.get(ctx, "one", src+"2")); err != nil {
		t.Fatal(err)
	}
	if l, err := f.list(ctx); err != nil || !slices.Equal(l, []remoteFile{{"one", 4}}) {
		t.Fatal(l, err)
	}
	if err := f.remove(ctx, "one"); err != nil {
		t.Fatal(err)
	}
}

func TestClientCert(t *testing.T) {
	c, k, err := newClientCert("host")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := clientCert(context.Background(), k+c, ""); err != nil {
		t.Error(err)
	}
	if _, _, err := clientCert(context.Background(), c, ""); codeName(err) != "bak_client_cert" {
		t.Error("a certificate without a key was accepted")
	}
	p, pub, err := newSSHKey("host")
	if err != nil {
		t.Fatal(err)
	}
	if s, err := readKey(p, ""); err != nil || publicText(s, "host") != pub {
		t.Error(err)
	}
}

func TestKeepPorts(t *testing.T) {
	got := string(keepPorts([]byte("[network]\nserver_port = 1\nserver_admin_port = 2\nx = 3\n"), []byte("server_port = 3979\nserver_admin_port = 3977\nx = 9\n")))
	if got != "[network]\nserver_port = 3979\nserver_admin_port = 3977\nx = 3\n" {
		t.Error(got)
	}
}

func TestPlanNext(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.Local) // a Friday
	if n := (&checkPlan{Every: "day", Time: "04:15"}).next(now); n == nil || n.Day() != 26 || n.Hour() != 4 {
		t.Error(n)
	}
	if n := (&checkPlan{Every: "week", Day: 5, Time: "11:00"}).next(now); n == nil || n.Month() != 1 || n.Day() != 1 {
		t.Error(n)
	}
	if (&checkPlan{Every: "off", Time: "04:15"}).next(now) != nil {
		t.Error("off")
	}
}
