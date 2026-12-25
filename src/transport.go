package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/textproto"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// Ways to the places where backups are kept. All of them write under a temporary name and rename
// the finished file, so that a half-sent backup never looks like a backup.

type remoteFile struct {
	Name string
	Size int64
}

type transport interface {
	open(ctx context.Context) error // signs in and creates the directory when it is missing
	put(ctx context.Context, local, name string) error
	get(ctx context.Context, name, local string) error
	list(ctx context.Context) ([]remoteFile, error)
	remove(ctx context.Context, name string) error
	close()
}

const (
	dialTime = 20 * time.Second
	idleTime = 2 * time.Minute // a connection that is silent for longer is dead
)

// idleConn gives up when nothing moves, but lets long transfers run as long as they need.
type idleConn struct{ net.Conn }

func (c idleConn) Read(b []byte) (int, error) {
	c.SetReadDeadline(time.Now().Add(idleTime))
	return c.Conn.Read(b)
}

func (c idleConn) Write(b []byte) (int, error) {
	c.SetWriteDeadline(time.Now().Add(idleTime))
	return c.Conn.Write(b)
}

func dial(ctx context.Context, host string, port int) (net.Conn, error) {
	d := net.Dialer{Timeout: dialTime}
	c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return nil, updateFail("bak_connect", err)
	}
	return idleConn{c}, nil
}

func newTransport(t *target, sl *sealer) (transport, error) {
	if err := t.check(); err != nil { // not only when it is saved
		return nil, err
	}
	plain := func(v string) (string, error) {
		if v == "" {
			return "", nil
		}
		return sl.open(v)
	}
	o := opened{target: t}
	var err error
	for _, f := range []struct{ to, from *string }{{&o.password, &t.Password}, {&o.key, &t.Key}, {&o.keyPass, &t.KeyPass}, {&o.clientKey, &t.ClientKey}} {
		if *f.to, err = plain(*f.from); err != nil {
			return nil, err
		}
	}
	switch t.Kind {
	case "folder":
		return &folder{dir: t.Path}, nil
	case "ftp", "ftps":
		return &ftpClient{opened: o}, nil
	case "sftp":
		return &sftpClient{sshLogin: sshLogin{opened: o}}, nil
	case "scp":
		return &scpClient{sshLogin: sshLogin{opened: o}}, nil
	case "smb":
		return &smbClient{opened: o}, nil
	}
	return nil, updateFail("bak_field", errors.New("kind"))
}

// opened is a target with its secrets in plain text, only while it is used.
type opened struct {
	*target
	password, key, keyPass, clientKey string
}

func partName(name string) string { return "." + name + ".part" }

/* ---- a directory of this server ---- */

type folder struct{ dir string }

func folderFail(err error) error {
	if errors.Is(err, os.ErrPermission) || strings.Contains(err.Error(), "read-only file system") {
		return updateFail("bak_folder", err)
	}
	return updateFail("bak_transfer", err)
}

func (f *folder) open(context.Context) error {
	if err := os.MkdirAll(f.dir, 0700); err != nil {
		return folderFail(err)
	}
	t, err := os.CreateTemp(f.dir, ".OpenTTDAdmin-*")
	if err != nil {
		return folderFail(err)
	}
	t.Close()
	os.Remove(t.Name())
	return nil
}

func (f *folder) put(ctx context.Context, local, name string) error {
	in, err := os.Open(local)
	if err != nil {
		return err
	}
	defer in.Close()
	part := filepath.Join(f.dir, partName(name))
	out, err := os.OpenFile(part, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return folderFail(err)
	}
	defer os.Remove(part)
	_, err = io.Copy(out, ctxReader{ctx, in})
	if e := out.Sync(); err == nil {
		err = e
	}
	if e := out.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(part, filepath.Join(f.dir, name))
	}
	if err != nil {
		return folderFail(err)
	}
	return nil
}

func (f *folder) get(ctx context.Context, name, local string) error {
	in, err := os.Open(filepath.Join(f.dir, name))
	if err != nil {
		return folderFail(err)
	}
	defer in.Close()
	return toFile(ctx, local, in)
}

func (f *folder) list(context.Context) ([]remoteFile, error) {
	es, err := os.ReadDir(f.dir)
	if err != nil {
		return nil, folderFail(err)
	}
	out := []remoteFile{}
	for _, e := range es {
		if fi, err := e.Info(); err == nil && fi.Mode().IsRegular() {
			out = append(out, remoteFile{e.Name(), fi.Size()})
		}
	}
	return out, nil
}

func (f *folder) remove(_ context.Context, name string) error {
	if err := os.Remove(filepath.Join(f.dir, name)); err != nil {
		return folderFail(err)
	}
	return nil
}

func (f *folder) close() {}

// ctxReader stops when the work is cancelled.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (r ctxReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(b)
}

func toFile(ctx context.Context, local string, in io.Reader) error {
	out, err := os.OpenFile(local, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, ctxReader{ctx, in})
	if e := out.Close(); err == nil {
		err = e
	}
	if err != nil {
		os.Remove(local)
		return updateFail("bak_transfer", err)
	}
	return nil
}

/* ---- FTP and FTPS ---- */

type ftpClient struct {
	opened
	conn net.Conn
	text *textproto.Conn
	tls  *tls.Config
	seen *x509.Certificate // what the server has shown
}

func ftpFail(err error) error {
	var u *updateError
	if errors.As(err, &u) {
		return err
	}
	return updateFail("bak_transfer", err)
}

func (f *ftpClient) tlsConfig() (*tls.Config, error) {
	c := &tls.Config{ServerName: f.Host, MinVersion: tls.VersionTLS12, InsecureSkipVerify: true, // checked below, also to show what is wrong
		ClientSessionCache: tls.NewLRUClientSessionCache(8)}
	var roots *x509.CertPool
	if f.TLSCheck == "ca" {
		roots = x509.NewCertPool()
		roots.AppendCertsFromPEM([]byte(f.CA))
	}
	c.VerifyConnection = func(s tls.ConnectionState) error {
		if len(s.PeerCertificates) == 0 {
			return updateFail("bak_cert", errors.New("the server has no certificate"))
		}
		f.seen = s.PeerCertificates[0]
		switch f.TLSCheck {
		case "none":
			return nil
		case "pin":
			if fingerprint(f.seen.Raw) != f.Pin {
				return updateFail("bak_pin", errors.New(fingerprint(f.seen.Raw)))
			}
			return nil
		}
		more := x509.NewCertPool()
		for _, i := range s.PeerCertificates[1:] {
			more.AddCert(i)
		}
		if _, err := f.seen.Verify(x509.VerifyOptions{DNSName: f.Host, Roots: roots, Intermediates: more}); err != nil {
			return updateFail("bak_cert", err)
		}
		return nil
	}
	if f.ClientCert != "" && f.clientKey != "" {
		k, err := tls.X509KeyPair([]byte(f.ClientCert), []byte(f.clientKey))
		if err != nil {
			return nil, updateFail("bak_client_cert", err)
		}
		c.Certificates = []tls.Certificate{k}
	}
	return c, nil
}

func fingerprint(der []byte) string {
	s := sha256.Sum256(der)
	return hex.EncodeToString(s[:])
}

func (f *ftpClient) cmd(expect int, format string, args ...any) (string, error) {
	if err := f.text.PrintfLine(format, args...); err != nil {
		return "", ftpFail(err)
	}
	return f.answer(expect)
}

func (f *ftpClient) answer(expect int) (string, error) {
	_, msg, err := f.text.ReadResponse(expect)
	if err != nil {
		return msg, ftpFail(err)
	}
	return msg, nil
}

func (f *ftpClient) secure() error {
	c := tls.Client(f.conn, f.tls)
	if err := c.Handshake(); err != nil {
		return ftpFail(err)
	}
	f.conn = c
	return nil
}

func (f *ftpClient) open(ctx context.Context) (err error) {
	if f.conn, err = dial(ctx, f.Host, f.Port); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { f.conn.Close() })
	defer stop()
	if f.Kind == "ftps" {
		if f.tls, err = f.tlsConfig(); err != nil {
			return err
		}
		if f.Implicit {
			if err = f.secure(); err != nil {
				return err
			}
		}
	}
	f.text = textproto.NewConn(f.conn)
	if _, err = f.answer(220); err != nil {
		return err
	}
	if f.Kind == "ftps" && !f.Implicit {
		if _, err = f.cmd(234, "AUTH TLS"); err != nil {
			return err
		}
		if err = f.secure(); err != nil {
			return err
		}
		f.text = textproto.NewConn(f.conn)
	}
	user := f.User
	if user == "" {
		user = "anonymous"
	}
	if err = f.text.PrintfLine("USER %s", user); err != nil {
		return ftpFail(err)
	}
	code, msg, err := f.text.ReadResponse(0)
	if err == nil && code == 331 {
		if err = f.text.PrintfLine("PASS %s", f.password); err == nil {
			code, msg, err = f.text.ReadResponse(0)
		}
	}
	if err != nil {
		return ftpFail(err)
	}
	if code != 230 {
		return updateFail("bak_login", fmt.Errorf("%d %s", code, msg))
	}
	if f.Kind == "ftps" {
		if _, err = f.cmd(200, "PBSZ 0"); err != nil {
			return err
		}
		if _, err = f.cmd(200, "PROT P"); err != nil {
			return err
		}
	}
	if _, err = f.cmd(200, "TYPE I"); err != nil {
		return err
	}
	if strings.HasPrefix(f.Path, "/") {
		if _, err = f.cmd(250, "CWD /"); err != nil {
			return err
		}
	}
	for _, p := range strings.Split(f.Path, "/") {
		if p == "" {
			continue
		}
		if _, err = f.cmd(250, "CWD %s", p); err != nil {
			if _, err = f.cmd(257, "MKD %s", p); err != nil {
				return updateFail("bak_folder_there", err)
			}
			if _, err = f.cmd(250, "CWD %s", p); err != nil {
				return updateFail("bak_folder_there", err)
			}
		}
	}
	return nil
}

var (
	epsvPort = regexp.MustCompile(`\(\|\|\|(\d+)\|\)`)
	pasvPort = regexp.MustCompile(`(\d+),(\d+),(\d+),(\d+),(\d+),(\d+)`)
)

// transfer runs a command that uses a data connection.
func (f *ftpClient) transfer(ctx context.Context, use func(net.Conn) error, format string, args ...any) error {
	var data net.Conn
	var wait net.Listener
	local, _, _ := net.SplitHostPort(f.conn.LocalAddr().String())
	v4 := net.ParseIP(local).To4()
	if f.Passive {
		// The address in the answer is ignored, behind NAT it is often a wrong one.
		port := 0
		msg, err := f.cmd(229, "EPSV")
		if m := epsvPort.FindStringSubmatch(msg); err == nil && m != nil {
			port, _ = strconv.Atoi(m[1])
		} else {
			if msg, err = f.cmd(227, "PASV"); err != nil {
				return err
			}
			if m := pasvPort.FindStringSubmatch(msg); m != nil {
				a, _ := strconv.Atoi(m[5])
				b, _ := strconv.Atoi(m[6])
				port = a<<8 + b
			}
		}
		peer, _, _ := net.SplitHostPort(f.conn.RemoteAddr().String())
		if data, err = dial(ctx, peer, port); err != nil {
			return err
		}
	} else {
		l, err := net.Listen("tcp", net.JoinHostPort(local, "0"))
		if err != nil {
			return ftpFail(err)
		}
		defer l.Close()
		wait = l
		port := l.Addr().(*net.TCPAddr).Port
		if v4 != nil {
			_, err = f.cmd(200, "PORT %d,%d,%d,%d,%d,%d", v4[0], v4[1], v4[2], v4[3], port>>8, port&255)
		} else {
			_, err = f.cmd(200, "EPRT |2|%s|%d|", local, port)
		}
		if err != nil {
			return err
		}
	}
	if _, err := f.cmd(1, format, args...); err != nil {
		if data != nil {
			data.Close()
		}
		return err
	}
	if wait != nil {
		wait.(*net.TCPListener).SetDeadline(time.Now().Add(dialTime))
		c, err := wait.Accept()
		if err != nil {
			return ftpFail(err)
		}
		data = idleConn{c}
	}
	stop := context.AfterFunc(ctx, func() { data.Close() })
	defer stop()
	if f.tls != nil { // resumes the session of the control connection, many servers insist on it
		data = tls.Client(data, f.tls)
	}
	err := use(data)
	if e := data.Close(); err == nil && e != nil && !errors.Is(e, net.ErrClosed) {
		err = e
	}
	if err != nil {
		return ftpFail(err)
	}
	_, err = f.answer(2)
	return err
}

func (f *ftpClient) put(ctx context.Context, local, name string) error {
	in, err := os.Open(local)
	if err != nil {
		return err
	}
	defer in.Close()
	err = f.transfer(ctx, func(c net.Conn) error {
		_, err := io.Copy(c, ctxReader{ctx, in})
		if t, ok := c.(*tls.Conn); ok && err == nil {
			// The server may have sent something, such as session tickets. Closing with unread data
			// would reset the connection before the server has read everything.
			if err = t.CloseWrite(); err == nil {
				stop := time.AfterFunc(10*time.Second, func() { t.NetConn().Close() })
				io.Copy(io.Discard, t)
				stop.Stop()
			}
		}
		return err
	}, "STOR %s", partName(name))
	if err != nil {
		f.cmd(250, "DELE %s", partName(name))
		return err
	}
	f.cmd(250, "DELE %s", name)
	if _, err = f.cmd(350, "RNFR %s", partName(name)); err == nil {
		_, err = f.cmd(250, "RNTO %s", name)
	}
	return err
}

func (f *ftpClient) get(ctx context.Context, name, local string) error {
	return f.transfer(ctx, func(c net.Conn) error { return toFile(ctx, local, c) }, "RETR %s", name)
}

func (f *ftpClient) list(ctx context.Context) ([]remoteFile, error) {
	var b bytes.Buffer
	read := func(c net.Conn) error { _, err := io.Copy(&b, io.LimitReader(c, 8<<20)); return err }
	out := []remoteFile{}
	if err := f.transfer(ctx, read, "MLSD"); err == nil {
		for _, l := range strings.Split(b.String(), "\n") {
			facts, name, ok := strings.Cut(strings.TrimRight(l, "\r"), " ")
			facts = strings.ToLower(facts)
			if !ok || !strings.Contains(";"+facts, ";type=file;") {
				continue
			}
			r := remoteFile{Name: name}
			for _, x := range strings.Split(facts, ";") {
				if v, ok := strings.CutPrefix(x, "size="); ok {
					r.Size, _ = strconv.ParseInt(v, 10, 64)
				}
			}
			out = append(out, r)
		}
		return out, nil
	}
	b.Reset()
	if err := f.transfer(ctx, read, "NLST"); err != nil {
		if strings.Contains(err.Error(), " 550 ") || strings.Contains(err.Error(), " 450 ") { // nothing there
			return out, nil
		}
		return nil, err
	}
	for _, l := range strings.Fields(b.String()) {
		n := path.Base(l)
		msg, err := f.cmd(213, "SIZE %s", n)
		if err != nil {
			continue // a directory
		}
		size, _ := strconv.ParseInt(strings.TrimSpace(msg), 10, 64)
		out = append(out, remoteFile{n, size})
	}
	return out, nil
}

func (f *ftpClient) remove(_ context.Context, name string) error {
	_, err := f.cmd(250, "DELE %s", name)
	return err
}

func (f *ftpClient) close() {
	if f.text != nil {
		f.conn.SetDeadline(time.Now().Add(5 * time.Second))
		f.text.PrintfLine("QUIT")
	}
	if f.conn != nil {
		f.conn.Close()
	}
}

/* ---- SSH: SFTP and SCP ---- */

type sshLogin struct {
	opened
	client *ssh.Client
}

var errHostKey = errors.New("host key")

func parseHostKey(line string) (ssh.PublicKey, error) {
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
	return k, err
}

// hostKeyText describes a key in the way of ssh-keygen -l.
func hostKeyText(k ssh.PublicKey) string {
	name := strings.ToUpper(strings.TrimPrefix(k.Type(), "ssh-"))
	if strings.HasPrefix(k.Type(), "ecdsa-") {
		name = "ECDSA"
	}
	return ssh.FingerprintSHA256(k) + " (" + name + ")"
}

// scanHostKey asks a server for the key it proves itself with.
func scanHostKey(ctx context.Context, host string, port int) (ssh.PublicKey, error) {
	c, err := dial(ctx, host, port)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	c.(idleConn).Conn.SetDeadline(time.Now().Add(dialTime))
	var key ssh.PublicKey
	_, _, _, err = ssh.NewClientConn(c, host, &ssh.ClientConfig{User: "OpenTTDAdmin",
		HostKeyAlgorithms: []string{ssh.KeyAlgoED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521, ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256},
		HostKeyCallback:   func(_ string, _ net.Addr, k ssh.PublicKey) error { key = k; return errHostKey }})
	if key == nil {
		return nil, updateFail("bak_connect", err)
	}
	return key, nil
}

func (l *sshLogin) signIn(ctx context.Context) error {
	if l.HostKey == "" {
		return updateFail("bak_no_host_key", nil)
	}
	want, err := parseHostKey(l.HostKey)
	if err != nil {
		return updateFail("bak_no_host_key", err)
	}
	cfg := &ssh.ClientConfig{User: l.User, Timeout: dialTime, HostKeyAlgorithms: []string{want.Type()},
		HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error {
			if !bytes.Equal(k.Marshal(), want.Marshal()) {
				return updateFail("bak_host_key", errors.New(hostKeyText(k)))
			}
			return nil
		}}
	if want.Type() == ssh.KeyAlgoRSA {
		cfg.HostKeyAlgorithms = []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
	}
	if l.key != "" {
		s, err := readKey(l.key, l.keyPass)
		if err != nil {
			return err
		}
		signers := []ssh.Signer{s}
		if l.SSHCert != "" {
			k, err := parseHostKey(l.SSHCert)
			cert, ok := k.(*ssh.Certificate)
			if err != nil || !ok {
				return updateFail("bak_field", errors.New("sshCert"))
			}
			cs, err := ssh.NewCertSigner(cert, s)
			if err != nil {
				return updateFail("bak_ssh_cert", err)
			}
			signers = []ssh.Signer{cs, s}
		}
		cfg.Auth = append(cfg.Auth, ssh.PublicKeys(signers...))
	}
	if l.password != "" {
		cfg.Auth = append(cfg.Auth, ssh.Password(l.password), ssh.KeyboardInteractive(func(_, _ string, q []string, echo []bool) ([]string, error) {
			a := make([]string, len(q))
			for i := range q {
				if !echo[i] {
					a[i] = l.password
				}
			}
			return a, nil
		}))
	}
	if len(cfg.Auth) == 0 {
		return updateFail("bak_no_login", nil)
	}
	c, err := dial(ctx, l.Host, l.Port)
	if err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	conn, chans, reqs, err := ssh.NewClientConn(c, l.Host, cfg)
	if err != nil {
		c.Close()
		var u *updateError
		switch {
		case errors.As(err, &u):
			return u
		case strings.Contains(err.Error(), "unable to authenticate"):
			return updateFail("bak_login", err)
		case strings.Contains(err.Error(), "no common algorithm for host key"): // it has other keys now
			return updateFail("bak_host_key", err)
		}
		return updateFail("bak_connect", err)
	}
	l.client = ssh.NewClient(conn, chans, reqs)
	return nil
}

func readKey(pem, pass string) (ssh.Signer, error) {
	s, err := ssh.ParsePrivateKey([]byte(pem))
	var locked *ssh.PassphraseMissingError
	if errors.As(err, &locked) {
		if pass == "" {
			return nil, updateFail("bak_key_locked", nil)
		}
		s, err = ssh.ParsePrivateKeyWithPassphrase([]byte(pem), []byte(pass))
	}
	if errors.Is(err, x509.IncorrectPasswordError) {
		return nil, updateFail("bak_key_locked", nil)
	}
	if err != nil {
		return nil, updateFail("bak_key", err)
	}
	return s, nil
}

func (l *sshLogin) dir() string {
	if l.Path == "" {
		return "."
	}
	return l.Path
}

func (l *sshLogin) close() {
	if l.client != nil {
		l.client.Close()
	}
}

type sftpClient struct {
	sshLogin
	c *sftp.Client
}

func (s *sftpClient) open(ctx context.Context) error {
	err := s.signIn(ctx)
	if err != nil {
		return err
	}
	if s.c, err = sftp.NewClient(s.client, sftp.UseConcurrentWrites(true)); err != nil {
		return updateFail("bak_transfer", err)
	}
	if err := s.c.MkdirAll(s.dir()); err != nil {
		return updateFail("bak_folder_there", err)
	}
	return nil
}

func (s *sftpClient) put(ctx context.Context, local, name string) error {
	in, err := os.Open(local)
	if err != nil {
		return err
	}
	defer in.Close()
	part, final := path.Join(s.dir(), partName(name)), path.Join(s.dir(), name)
	out, err := s.c.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return updateFail("bak_folder_there", err)
	}
	stop := context.AfterFunc(ctx, func() { s.client.Close() })
	defer stop()
	_, err = out.ReadFrom(in)
	if e := out.Close(); err == nil {
		err = e
	}
	if err == nil {
		if err = s.c.PosixRename(part, final); err != nil { // not every server knows it
			s.c.Remove(final)
			err = s.c.Rename(part, final)
		}
	}
	if err != nil {
		s.c.Remove(part)
		return updateFail("bak_transfer", err)
	}
	return nil
}

func (s *sftpClient) get(ctx context.Context, name, local string) error {
	in, err := s.c.Open(path.Join(s.dir(), name))
	if err != nil {
		return updateFail("bak_transfer", err)
	}
	defer in.Close()
	stop := context.AfterFunc(ctx, func() { s.client.Close() })
	defer stop()
	out, err := os.OpenFile(local, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = in.WriteTo(out)
	if e := out.Close(); err == nil {
		err = e
	}
	if err != nil {
		os.Remove(local)
		return updateFail("bak_transfer", err)
	}
	return nil
}

func (s *sftpClient) list(ctx context.Context) ([]remoteFile, error) {
	es, err := s.c.ReadDirContext(ctx, s.dir())
	if err != nil {
		return nil, updateFail("bak_transfer", err)
	}
	out := []remoteFile{}
	for _, e := range es {
		if e.Mode().IsRegular() {
			out = append(out, remoteFile{e.Name(), e.Size()})
		}
	}
	return out, nil
}

func (s *sftpClient) remove(_ context.Context, name string) error {
	if err := s.c.Remove(path.Join(s.dir(), name)); err != nil {
		return updateFail("bak_transfer", err)
	}
	return nil
}

func (s *sftpClient) close() {
	if s.c != nil {
		s.c.Close()
	}
	s.sshLogin.close()
}

// scpClient needs a shell on the server. The directory and the names hold only characters that no
// shell treats specially, see target.check.
type scpClient struct{ sshLogin }

func (s *scpClient) run(ctx context.Context, command string, talk func(io.WriteCloser, *bufio.Reader) error) error {
	n, err := s.client.NewSession()
	if err != nil {
		return updateFail("bak_transfer", err)
	}
	defer n.Close()
	stop := context.AfterFunc(ctx, func() { s.client.Close() })
	defer stop()
	var said bytes.Buffer
	n.Stderr = &said
	in, err := n.StdinPipe()
	if err != nil {
		return updateFail("bak_transfer", err)
	}
	out, err := n.StdoutPipe()
	if err != nil {
		return updateFail("bak_transfer", err)
	}
	if err = n.Start(command); err == nil {
		if talk != nil {
			err = talk(in, bufio.NewReader(out))
		}
		in.Close()
		if err != nil {
			n.Close()
		}
		if e := n.Wait(); err == nil {
			err = e
		}
	}
	if err != nil {
		return updateFail("bak_transfer", fmt.Errorf("%w %s", err, strings.TrimSpace(said.String())))
	}
	return nil
}

func (s *scpClient) at(name string) string { return "'" + path.Join(s.dir(), name) + "'" }

func (s *scpClient) open(ctx context.Context) error {
	if err := s.signIn(ctx); err != nil {
		return err
	}
	if err := s.run(ctx, "mkdir -p "+s.at("")+" && test -w "+s.at(""), nil); err != nil {
		return updateFail("bak_folder_there", err)
	}
	return nil
}

func scpAnswer(r *bufio.Reader) error {
	b, err := r.ReadByte()
	if err != nil {
		return err
	}
	if b == 0 {
		return nil
	}
	l, _ := r.ReadString('\n')
	return errors.New(strings.TrimSpace(l))
}

func (s *scpClient) put(ctx context.Context, local, name string) error {
	f, err := os.Open(local)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	err = s.run(ctx, "scp -q -t "+s.at(partName(name)), func(w io.WriteCloser, r *bufio.Reader) error {
		if err := scpAnswer(r); err != nil {
			return err
		}
		fmt.Fprintf(w, "C0600 %d %s\n", fi.Size(), partName(name))
		if err := scpAnswer(r); err != nil {
			return err
		}
		if _, err := io.CopyN(w, f, fi.Size()); err != nil {
			return err
		}
		if _, err := w.Write([]byte{0}); err != nil {
			return err
		}
		return scpAnswer(r)
	})
	if err != nil {
		s.run(ctx, "rm -f "+s.at(partName(name)), nil)
		return err
	}
	return s.run(ctx, "mv -f "+s.at(partName(name))+" "+s.at(name), nil)
}

func (s *scpClient) get(ctx context.Context, name, local string) error {
	return s.run(ctx, "scp -q -f "+s.at(name), func(w io.WriteCloser, r *bufio.Reader) error {
		w.Write([]byte{0})
		l, err := r.ReadString('\n')
		if err != nil {
			return err
		}
		p := strings.SplitN(l, " ", 3)
		size := int64(-1)
		if len(p) == 3 && strings.HasPrefix(l, "C") {
			size, _ = strconv.ParseInt(p[1], 10, 64)
		}
		if size < 0 {
			return errors.New(strings.TrimSpace(strings.TrimLeft(l, "\x01\x02")))
		}
		w.Write([]byte{0})
		if err := toFile(ctx, local, io.LimitReader(r, size)); err != nil {
			return err
		}
		if fi, err := os.Stat(local); err != nil || fi.Size() != size {
			return io.ErrUnexpectedEOF
		}
		err = scpAnswer(r)
		w.Write([]byte{0})
		return err
	})
}

func (s *scpClient) list(ctx context.Context) ([]remoteFile, error) {
	out := []remoteFile{}
	err := s.run(ctx, "LC_ALL=C ls -ln "+s.at(""), func(_ io.WriteCloser, r *bufio.Reader) error {
		sc := bufio.NewScanner(r)
		for sc.Scan() {
			if p := strings.Fields(sc.Text()); len(p) == 9 && strings.HasPrefix(p[0], "-") {
				size, _ := strconv.ParseInt(p[4], 10, 64)
				out = append(out, remoteFile{p[8], size})
			}
		}
		return sc.Err()
	})
	return out, err
}

func (s *scpClient) remove(ctx context.Context, name string) error {
	return s.run(ctx, "rm "+s.at(name), nil)
}

/* ---- SMB through smbclient ---- */

type smbClient struct {
	opened
	tmp  string
	args []string
}

func (s *smbClient) sub() string {
	return strings.Trim(strings.ReplaceAll(s.Path, "/", `\`), `\`)
}

func (s *smbClient) cd() string { return `cd "\` + s.sub() + `"` }

func (s *smbClient) open(ctx context.Context) (err error) {
	if _, err := exec.LookPath("smbclient"); err != nil {
		return updateFail("bak_tool", errors.New("samba-client"))
	}
	if s.tmp, err = os.MkdirTemp("", "smb-"); err != nil {
		return err
	}
	user := s.User
	if user == "" {
		user = "guest"
	}
	login := "username = " + user + "\npassword = " + s.password + "\n"
	if s.Domain != "" {
		login += "domain = " + s.Domain + "\n"
	}
	// The password goes through a private file, never through the command line.
	if err := os.WriteFile(filepath.Join(s.tmp, "login"), []byte(login), 0600); err != nil {
		return err
	}
	s.args = []string{"//" + s.Host + "/" + s.Share, "-A", filepath.Join(s.tmp, "login"), "-p", strconv.Itoa(s.Port), "--option=client min protocol=SMB2", "-t", "60"}
	if s.SMBEncrypt {
		s.args = append(s.args, "--client-protection=encrypt")
	}
	cmds, at := []string{}, ""
	for _, p := range strings.Split(s.sub(), `\`) {
		if p != "" {
			at = strings.TrimPrefix(at+`\`+p, `\`)
			cmds = append(cmds, `mkdir "`+at+`"`)
		}
	}
	_, err = s.run(ctx, append(cmds, s.cd(), "ls"), "NT_STATUS_OBJECT_NAME_COLLISION")
	return err
}

func (s *smbClient) run(ctx context.Context, cmds []string, ignore ...string) (string, error) {
	c := exec.CommandContext(ctx, "smbclient", append(slices.Clone(s.args), "-c", strings.Join(cmds, "; "))...)
	c.Dir, c.Env = s.tmp, append(os.Environ(), "HOME="+s.tmp, "LC_ALL=C")
	b, err := c.CombinedOutput()
	text := string(b)
	if strings.Contains(text, "Could not determine network interfaces") && !slices.Contains(s.args, "--option=interfaces=127.0.0.1/8") {
		// A service may not list the network interfaces, and a client does not need them.
		s.args = append(s.args, "--option=interfaces=127.0.0.1/8")
		return s.run(ctx, cmds, ignore...)
	}
	bad := []string{}
	for _, l := range strings.Split(text, "\n") {
		if strings.Contains(l, "NT_STATUS_") && !slices.ContainsFunc(ignore, func(i string) bool { return strings.Contains(l, i) }) {
			bad = append(bad, strings.TrimSpace(l))
		}
	}
	if err == nil && len(bad) == 0 {
		return text, nil
	}
	if err != nil && len(bad) == 0 {
		if len(ignore) > 0 && strings.Contains(text, "NT_STATUS_") {
			return text, nil
		}
		bad = []string{strings.TrimSpace(text[max(0, len(text)-300):])}
	}
	why := errors.New(strings.Join(bad, " / "))
	switch {
	case strings.Contains(why.Error(), "NT_STATUS_LOGON_FAILURE"):
		return "", updateFail("bak_login", why)
	case strings.Contains(why.Error(), "NT_STATUS_BAD_NETWORK_NAME"):
		return "", updateFail("bak_share", why)
	case strings.Contains(why.Error(), "NT_STATUS_ACCESS_DENIED"):
		return "", updateFail("bak_folder_there", why)
	}
	return "", updateFail("bak_transfer", why)
}

func (s *smbClient) put(ctx context.Context, local, name string) error {
	_, err := s.run(ctx, []string{s.cd(), `put "` + local + `" "` + partName(name) + `"`, `del "` + name + `"`, `rename "` + partName(name) + `" "` + name + `"`},
		"NT_STATUS_NO_SUCH_FILE", "NT_STATUS_OBJECT_NAME_NOT_FOUND")
	return err
}

func (s *smbClient) get(ctx context.Context, name, local string) error {
	_, err := s.run(ctx, []string{s.cd(), `get "` + name + `" "` + local + `"`})
	return err
}

var smbLine = regexp.MustCompile(`^  (\S+)\s+([A-Z]*)\s+(\d+)  \w{3} \w{3}\s`)

func (s *smbClient) list(ctx context.Context) ([]remoteFile, error) {
	text, err := s.run(ctx, []string{s.cd(), "ls"})
	if err != nil {
		return nil, err
	}
	out := []remoteFile{}
	for _, l := range strings.Split(text, "\n") {
		if m := smbLine.FindStringSubmatch(l); m != nil && !strings.Contains(m[2], "D") {
			size, _ := strconv.ParseInt(m[3], 10, 64)
			out = append(out, remoteFile{m[1], size})
		}
	}
	return out, nil
}

func (s *smbClient) remove(ctx context.Context, name string) error {
	_, err := s.run(ctx, []string{s.cd(), `del "` + name + `"`})
	return err
}

func (s *smbClient) close() {
	if s.tmp != "" {
		os.RemoveAll(s.tmp)
	}
}
