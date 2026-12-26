package main

import (
	"strings"
	"testing"
	"time"
)

func TestFindPlayer(t *testing.T) {
	list := []Client{{ID: 2, Name: "Bob"}, {ID: 3, Name: "Bob the Builder"}, {ID: 4, Name: "Žofie"}, {ID: 5, Name: "7"}}
	for _, c := range []struct {
		text   string
		id     uint32
		reason string
	}{{"bob", 2, ""}, {"Bob be nice", 2, "be nice"}, {"bob the builder out", 3, "out"}, {"žofie nech toho", 4, "nech toho"}, {"#3 x y", 3, "x y"}, {"7", 5, ""}, {"4", 4, ""}, {"Bobby", 0, ""}, {"", 0, ""}} {
		who, reason, ok := findPlayer(c.text, list)
		if who.ID != c.id || reason != c.reason || ok != (c.id != 0) {
			t.Errorf("%q: %d %q %v", c.text, who.ID, reason, ok)
		}
	}
}

func TestHistoryText(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	text := historyText("Bob", strings.Repeat("A", 64), []*pastVisit{
		{Name: "Bob", IP: "192.0.2.7", Start: at.Add(time.Hour), Lines: []ChatMessage{}},
		{Name: "Bob", IP: "192.0.2.1", Start: at, End: &at, Reason: "kicked", All: []logLine{{ChatMessage: ChatMessage{Time: at, Kind: "chat", Author: "Bob", Text: "hello"}}, {ChatMessage: ChatMessage{Time: at, Kind: "company", Author: "Bob", Company: 3}}}},
	}, map[int]string{3: "Rail"})
	a, b := strings.Index(text, "192.0.2.1"), strings.Index(text, "192.0.2.7")
	if a < 0 || b < a || !strings.Contains(text, "Bob: hello") || !strings.Contains(text, "* Bob joined company Rail (#3)") || !strings.Contains(text, "(kicked)") || !strings.Contains(text, "still here") {
		t.Error(text)
	}
}

func TestLeaveReason(t *testing.T) {
	if leaveReason(12) != "kicked" || leaveReason(17) != "slow" || leaveReason(99) != "error" {
		t.Error("reasons")
	}
	for k, want := range map[string]bool{"-": true, strings.Repeat("AB", 32): true, "AB": false, strings.Repeat("x", 64): false} {
		if validKey(k) != want {
			t.Errorf("key %q", k)
		}
	}
}
