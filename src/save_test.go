package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScriptChunk(t *testing.T) {
	ours := usedScript{Name: scriptName, Number: 1}
	h := []byte{0x1A, 4, 'n', 'a', 'm', 'e', 0x1A, 8, 's', 'e', 't', 't', 'i', 'n', 'g', 's', 6, 7, 'v', 'e', 'r', 's', 'i', 'o', 'n', 0}
	body := []byte{0, 0, 0xFF, 0xFF, 0xFF, 0xFF, 0}
	raw := append(append(append([]byte{byte(len(h) + 1)}, h...), append([]byte{byte(len(body) + 1)}, body...)...), 0)
	c := &cursor{b: raw}
	out, err := scriptChunk(c, ours, false)
	if err != nil || c.pos != len(raw) {
		t.Fatal(err, c.pos)
	}
	// Attaching twice must be possible and change nothing.
	again, err := scriptChunk(&cursor{b: out}, ours, false)
	if err != nil || string(again) != string(out) {
		t.Fatal(err)
	}
	other := append([]byte{}, raw...)
	copy(other[len(h)+2:], []byte{3, 'a', 'b', 'c'})
	if _, err := scriptChunk(&cursor{b: other}, ours, false); err != errOtherScript {
		t.Fatal("a foreign script must be kept:", err)
	}
	named := append([]byte{3, 'a', 'b', 'c'}, body[1:]...)
	other = append(append(append([]byte{byte(len(h) + 1)}, h...), append([]byte{byte(len(named) + 1)}, named...)...), 0)
	if b, err := scriptChunk(&cursor{b: other}, usedScript{Name: "New one", Number: 7, Settings: "a=1"}, true); err != nil || !strings.Contains(string(b), "\x07New one\x03a=1\x00\x00\x00\x07\x00") {
		t.Fatalf("a script must be replaced when it is asked for: %q %v", b, err)
	}
}

// Uses a real save when OPENTTD_TEST_SAVE names one.
func TestAttachScript(t *testing.T) {
	from := os.Getenv("OPENTTD_TEST_SAVE")
	if from == "" {
		t.Skip("no save given")
	}
	to := filepath.Join(t.TempDir(), "x.sav")
	if err := attachScript(from, to); err != nil {
		t.Fatal(err)
	}
	if !completeSave(to) {
		t.Fatal("the result is not complete")
	}
}
