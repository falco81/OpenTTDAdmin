package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScriptChunk(t *testing.T) {
	h := []byte{0x1A, 4, 'n', 'a', 'm', 'e', 0x1A, 8, 's', 'e', 't', 't', 'i', 'n', 'g', 's', 6, 7, 'v', 'e', 'r', 's', 'i', 'o', 'n', 0}
	body := []byte{0, 0, 0xFF, 0xFF, 0xFF, 0xFF, 0}
	raw := append(append(append([]byte{byte(len(h) + 1)}, h...), append([]byte{byte(len(body) + 1)}, body...)...), 0)
	c := &cursor{b: raw}
	out, err := scriptChunk(c)
	if err != nil || c.pos != len(raw) {
		t.Fatal(err, c.pos)
	}
	// Attaching twice must be possible and change nothing.
	again, err := scriptChunk(&cursor{b: out})
	if err != nil || string(again) != string(out) {
		t.Fatal(err)
	}
	other := append([]byte{}, raw...)
	copy(other[len(h)+2:], []byte{3, 'a', 'b', 'c'})
	if _, err := scriptChunk(&cursor{b: other}); err != errOtherScript {
		t.Fatal("a foreign script must be kept:", err)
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
