package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

const (
	cookieName  = "__Host-openttdadmin"
	sessionTime = 7 * 24 * time.Hour
)

var adminName = regexp.MustCompile(`^[A-Za-z0-9._-]{2,32}$`)

func hashPassword(pw string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	k := argon2.IDKey([]byte(pw), salt, 2, 32*1024, 2, 32)
	e := base64.RawStdEncoding.EncodeToString
	return fmt.Sprintf("$argon2id$v=19$m=32768,t=2,p=2$%s$%s", e(salt), e(k))
}

func checkPassword(hash, pw string) bool {
	p := strings.Split(hash, "$")
	if len(p) != 6 {
		return false
	}
	var m, t uint32
	var par uint8
	if _, err := fmt.Sscanf(p[3], "m=%d,t=%d,p=%d", &m, &t, &par); err != nil {
		return false
	}
	salt, e1 := base64.RawStdEncoding.DecodeString(p[4])
	want, e2 := base64.RawStdEncoding.DecodeString(p[5])
	if e1 != nil || e2 != nil || len(want) == 0 {
		return false
	}
	return subtle.ConstantTimeCompare(argon2.IDKey([]byte(pw), salt, t, m, par, uint32(len(want))), want) == 1
}

func validPassword(pw string) error {
	if n := utf8.RuneCountInString(pw); n < 10 || len(pw) > 200 {
		return errors.New("password_length")
	}
	return nil
}

var dummyHash = sync.OnceValue(func() string { return hashPassword("not a real password") })

// throttle limits failed logins per address and per account.
type throttle struct {
	mu   sync.Mutex
	hits map[string][]time.Time
	busy chan struct{} // bounds concurrent password hashing
}

func newThrottle() *throttle {
	return &throttle{hits: map[string][]time.Time{}, busy: make(chan struct{}, 2)}
}

func (t *throttle) blocked(keys ...string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	cut := time.Now().Add(-10 * time.Minute)
	for k, v := range t.hits {
		for len(v) > 0 && v[0].Before(cut) {
			v = v[1:]
		}
		if len(v) == 0 {
			delete(t.hits, k)
		} else {
			t.hits[k] = v
		}
	}
	for _, k := range keys {
		if len(t.hits[k]) >= 8 {
			return true
		}
	}
	return false
}

func (t *throttle) fail(keys ...string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, k := range keys {
		t.hits[k] = append(t.hits[k], time.Now())
	}
}

func (t *throttle) clear(keys ...string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, k := range keys {
		delete(t.hits, k)
	}
}

// clientIP trusts X-Real-IP because only the local nginx can reach this service.
func clientIP(r *http.Request) string {
	if ip := net.ParseIP(r.Header.Get("X-Real-IP")); ip != nil {
		return ip.String()
	}
	h, _, _ := net.SplitHostPort(r.RemoteAddr)
	return h
}

func (s *server) login(w http.ResponseWriter, r *http.Request) {
	var in struct{ Name, Password string }
	if !readJSON(w, r, &in) {
		return
	}
	name := strings.ToLower(in.Name)
	// Keying the account by address too keeps strangers from locking an administrator out.
	ipKey, accKey := "ip:"+clientIP(r), "acc:"+name+"@"+clientIP(r)
	if s.limit.blocked(ipKey, accKey) {
		fail(w, http.StatusTooManyRequests, "too_many_attempts")
		return
	}
	var id int64
	var real, hash string
	err := s.db.db.QueryRow(`SELECT id,name,password FROM admins WHERE name=?`, in.Name).Scan(&id, &real, &hash)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		oops(w, err)
		return
	}
	if err != nil {
		hash = dummyHash()
	}
	s.limit.busy <- struct{}{}
	ok := checkPassword(hash, in.Password)
	<-s.limit.busy
	if !ok || id == 0 {
		s.limit.fail(ipKey, accKey)
		s.db.addAudit("-", "login_failed", fmt.Sprintf("%.64s from %s", in.Name, clientIP(r)))
		fail(w, http.StatusUnauthorized, "bad_login")
		return
	}
	s.limit.clear(ipKey, accKey)
	token := make([]byte, 32)
	rand.Read(token)
	sum := sha256.Sum256(token)
	now := time.Now().UTC()
	if _, err := s.db.db.Exec(`INSERT INTO sessions VALUES (?,?,?)`, sum[:], id, now.Add(sessionTime)); err != nil {
		oops(w, err)
		return
	}
	s.db.db.Exec(`UPDATE admins SET last_login=? WHERE id=?`, now, id)
	s.db.addAudit(real, "login", clientIP(r))
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: base64.RawURLEncoding.EncodeToString(token), Path: "/",
		MaxAge: int(sessionTime.Seconds()), HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
	reply(w, map[string]any{"ok": true})
}

func sessionToken(r *http.Request) []byte {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return nil
	}
	t, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil || len(t) != 32 {
		return nil
	}
	sum := sha256.Sum256(t)
	return sum[:]
}

func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	if t := sessionToken(r); t != nil {
		s.db.db.Exec(`DELETE FROM sessions WHERE token=?`, t)
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/", MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
	reply(w, map[string]any{"ok": true})
}

func (s *server) current(r *http.Request) *Admin {
	t := sessionToken(r)
	if t == nil {
		return nil
	}
	a := &Admin{}
	err := s.db.db.QueryRow(`SELECT a.id,a.name,a.lang,a.created FROM sessions s JOIN admins a ON a.id=s.admin_id
		WHERE s.token=? AND s.expires>?`, t, time.Now().UTC()).Scan(&a.ID, &a.Name, &a.Lang, &a.Created)
	if err != nil {
		return nil
	}
	return a
}

type handler func(w http.ResponseWriter, r *http.Request, a *Admin)

// sameOrigin rejects cross-site state changes in addition to SameSite cookies.
func sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	return o == "https://"+r.Host || o == "http://"+r.Host
}

func (s *server) auth(h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a := s.current(r)
		if a == nil {
			fail(w, http.StatusUnauthorized, "not_logged_in")
			return
		}
		if (r.Method != http.MethodGet && r.Method != http.MethodHead || r.Header.Get("Upgrade") != "") && !sameOrigin(r) {
			fail(w, http.StatusForbidden, "bad_origin")
			return
		}
		h(w, r, a)
	}
}
