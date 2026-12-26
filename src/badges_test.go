package main

import (
	"testing"
	"time"
)

func TestBadges(t *testing.T) {
	b := &badges{Tags: standardBadges(), Old: []string{"§"}}
	for raw, want := range map[string]string{"[Admin] Falco": "Falco", "[mod] [VIP]  Bob": "Bob", "§ Eve": "Eve", "[Admin]": "[Admin]", "Admin": "Admin", "[CZ] Jan": "[CZ] Jan", "Ž": "Ž"} {
		if got := b.bare(raw); got != want {
			t.Errorf("%q: %q", raw, got)
		}
	}
	for _, tag := range []string{"[Admin]", "©", "«Šéf»", "[+]"} {
		if !validTag.MatchString(tag) {
			t.Error(tag)
		}
	}
	for _, tag := range []string{"Bob", "★", "[a b]", `["]`, `[\]`, "[1234567890123]", ""} {
		if validTag.MatchString(tag) {
			t.Errorf("%q was accepted", tag)
		}
	}
}

func TestRenamesEnd(t *testing.T) {
	r, n, now := renamed{}, 0, time.Now()
	for i := range 100 {
		if r.may(7, now.Add(time.Duration(i)*time.Second)) {
			n++
		}
	}
	if n != renamesAtMost || !r.may(7, now.Add(time.Hour)) {
		t.Error(n)
	}
}

func TestTaggedClient(t *testing.T) {
	g := newGame("", nil, newHub())
	g.bare = (&badges{Tags: standardBadges()}).bare
	var said []ChatMessage
	g.onChat = func(m ChatMessage) { said = append(said, m) }
	g.clients[7] = &Client{ID: 7, Name: "Falco", raw: "Falco", Company: spectator}
	upd := func(name string) {
		p := pkt(srvClientUpd).u32(7).str(name).u8(255)
		g.handle(srvClientUpd, &reader{b: p.b[1:]})
	}
	upd("[Admin] Falco")
	if c := g.clients[7]; c.Name != "Falco" || c.raw != "[Admin] Falco" || len(said) != 1 || said[0].Kind != "tagged" || said[0].Text != "[Admin] Falco" {
		t.Fatalf("%+v %+v", c, said)
	}
	said = nil
	upd("Fred")
	if len(said) != 1 || said[0].Kind != "rename" || said[0].Text != "Fred" {
		t.Fatalf("%+v", said)
	}
}
