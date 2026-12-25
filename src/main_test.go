package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestRatchet(t *testing.T) {
	key, nonce := bytes.Repeat([]byte{7}, 32), bytes.Repeat([]byte{9}, 24)
	a, _ := newRatchet(key, nonce)
	b, _ := newRatchet(key, nonce)
	for i := 0; i < 5; i++ {
		msg := bytes.Repeat([]byte{byte(i)}, i*37)
		c, err := a.seal(msg, nil)
		if err != nil {
			t.Fatal(err)
		}
		p, err := b.open(c)
		if err != nil || !bytes.Equal(p, msg) {
			t.Fatalf("packet %d: %v", i, err)
		}
	}
}

func TestPassword(t *testing.T) {
	h := hashPassword("long enough 1")
	if !checkPassword(h, "long enough 1") || checkPassword(h, "long enough 2") || checkPassword("x", "y") {
		t.Fatal("password check is broken")
	}
}

func TestQuote(t *testing.T) {
	if q := quote("a\"b\n\\c"); q != `"a\"bc"` {
		t.Fatal(q)
	}
}

func TestSavePath(t *testing.T) {
	s := &server{cfg: &Config{OpenTTDDir: "/x"}}
	for _, n := range []string{"../a.sav", "a/b.sav", ".hidden.sav", "a.txt", "", "a..sav", "a\x00.sav"} {
		if _, ok := s.savePath(n, false); ok {
			t.Errorf("%q must be rejected", n)
		}
	}
	if p, ok := s.savePath("Můj save 1.sav", true); !ok || p != "/x/save/autosave/Můj save 1.sav" {
		t.Error(p, ok)
	}
}

func TestCompleteSave(t *testing.T) {
	d := t.TempDir()
	w := func(n, c string) string { p := filepath.Join(d, n); os.WriteFile(p, []byte(c), 0600); return p }
	if completeSave(w("a", "OTTX\x00\x00\x00\x00....")) || !completeSave(w("b", "OTTX\x00\x00\x00\x00....YZ")) || completeSave(w("c", "hello world")) {
		t.Fatal("incomplete saves are not recognised")
	}
}

func TestDates(t *testing.T) {
	if d := gameDate(712223); d != "1950-01-01" {
		t.Fatal(d)
	}
}

func TestSecretsHidden(t *testing.T) {
	for _, l := range []string{`setting network.server_password "abc def"`, `rcon_pw = abc def`} {
		if r := secretArg.ReplaceAllString(l, "${1}…"); bytes.Contains([]byte(r), []byte("def")) {
			t.Error(r)
		}
	}
}
