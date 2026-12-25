package main

import "testing"

func TestHarmless(t *testing.T) {
	in := "2026-12-25T20:56:53+0100 host openttd[12]: [2026-12-25 20:56:53] client 203.0.113.9 and 2001:db8::1:2:3 or ::ffff:203.0.113.9 key 0123456789abcdef0123456789abcdef01\nvia 127.0.0.1 say !join 3 secret\nset rcon_password abc def\n16.0 at 20:56:53\n"
	want := "2026-12-25T20:56:53+0100 host openttd[12]: [2026-12-25 20:56:53] client (address) and (address) or ::ffff:(address) key (key)\nvia 127.0.0.1 say !join …\nset rcon_password …\n16.0 at 20:56:53\n"
	if out := string(harmless([]byte(in))); out != want {
		t.Fatal(out)
	}
}

func TestRecentSamples(t *testing.T) {
	s := &status{}
	for i := range recentMost + 5 {
		s.remember(&statusNow{Values: figures{"x": float64(i)}})
	}
	if len(s.recent) != recentMost || s.recent[0].values["x"] != 5 {
		t.Fatal(len(s.recent), s.recent[0])
	}
}
