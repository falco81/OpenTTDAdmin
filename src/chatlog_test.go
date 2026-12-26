package main

import (
	"strings"
	"testing"
)

func TestLogFilter(t *testing.T) {
	get := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	where, args, err := logFilter(get(map[string]string{"q": "50%", "from": "2026-01-02T03:04:05Z", "who": strings.Repeat("A", 64), "groups": "commands,trouble", "before": "7"}))
	if err != nil || strings.Count(where, "?") != len(args) || args[0] != `%50\%%` || !strings.Contains(where, "c.kind IN (?,?,?,?,?)") {
		t.Error(where, args, err)
	}
	for _, bad := range []map[string]string{{"from": "yesterday"}, {"who": "x' OR 1"}, {"groups": "nonsense"}, {"before": "x"}} {
		if _, _, err := logFilter(get(bad)); err == nil {
			t.Error(bad)
		}
	}
}

func TestPlainLine(t *testing.T) {
	company := func(int) string { return "Rail" }
	for want, m := range map[string]ChatMessage{
		"Bob > !join 8 …":             {Kind: "command", Author: "Bob", Text: "!join 8 …"},
		"Server -> Bob: a / b":        {Kind: "answer", Author: "Bob", Company: 3, Text: "a\nb"},
		"Server -> Rail: x":           {Kind: "notice", Company: 3, Text: "x"},
		"Server -> everyone: x":       {Kind: "notice", Text: "x"},
		"* Bob changed the name to Z": {Kind: "rename", Author: "Bob", Text: "Z"},
		"* paused":                    {Kind: "paused"},
	} {
		if got := plainLine(m, company); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

func TestPlayerConsole(t *testing.T) {
	if m := playerConsole.FindStringSubmatch("[net:3] [rcon] Client-id 12 executed: pause"); m == nil || m[1] != "12" || m[2] != "pause" {
		t.Error(m)
	}
}
