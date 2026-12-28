package main

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
)

const scriptName = "OpenTTDAdmin"

var errOtherScript = errors.New("the game already uses another game script")

// cursor walks through the uncompressed contents of a saved game.
type cursor struct {
	b   []byte
	pos int
	err error
}

func (c *cursor) take(n int) []byte {
	if c.err != nil || n < 0 || c.pos+n > len(c.b) {
		if c.err == nil {
			c.err = errors.New("unexpected end of the saved game")
		}
		return make([]byte, max(0, min(n, 8)))
	}
	v := c.b[c.pos : c.pos+n]
	c.pos += n
	return v
}

func (c *cursor) u8() int { return int(c.take(1)[0]) }

// gamma reads the variable length number format of saved games.
func (c *cursor) gamma() int {
	i := c.u8()
	extra := 0
	switch {
	case i&0x80 == 0:
		return i
	case i&0x40 == 0:
		i, extra = i&0x3F, 1
	case i&0x20 == 0:
		i, extra = i&0x1F, 2
	case i&0x10 == 0:
		i, extra = i&0x0F, 3
	default:
		i, extra = 0, 4
	}
	for ; extra > 0; extra-- {
		i = i<<8 | c.u8()
	}
	return i
}

func appendGamma(b []byte, i int) []byte {
	switch {
	case i < 1<<7:
		return append(b, byte(i))
	case i < 1<<14:
		return append(b, 0x80|byte(i>>8), byte(i))
	}
	return append(b, 0xC0|byte(i>>16), byte(i>>8), byte(i))
}

// scriptChunk returns the replaced contents of the chunk that names the game script.
func scriptChunk(c *cursor, want usedScript, force bool) ([]byte, error) {
	head := c.take(c.gamma() - 1)
	body := c.take(c.gamma() - 1)
	if c.u8() != 0 || c.err != nil {
		return nil, errors.New("unknown layout of the game script data")
	}
	h, old := &cursor{b: head}, &cursor{b: body}
	var data []byte
	for {
		kind := h.u8()
		if kind == 0 {
			break
		}
		field := string(h.take(h.gamma()))
		if h.err != nil {
			return nil, h.err
		}
		switch {
		case field == "name" && kind&0x0F == 10:
			if name := string(old.take(old.gamma())); name != "" && name != want.Name && !force {
				return nil, errOtherScript
			}
			data = append(appendGamma(data, len(want.Name)), want.Name...)
		case field == "settings" && kind&0x0F == 10:
			old.take(old.gamma())
			data = append(appendGamma(data, len(want.Settings)), want.Settings...)
		case field == "version" && kind == 6:
			old.take(4)
			data = binary.BigEndian.AppendUint32(data, uint32(int32(want.Number)))
		default:
			return nil, fmt.Errorf("unknown field %q (%d) in the game script data", field, kind)
		}
	}
	data = append(data, 0) // the script has not stored any data yet
	out := append(appendGamma(nil, len(head)+1), head...)
	out = append(appendGamma(out, len(data)+1), data...)
	return append(out, 0), old.err
}

// attachScript copies a saved game and makes it use the game script of OpenTTDAdmin, unless it has another one.
func attachScript(from, to string) error {
	return changeScript(from, to, usedScript{Name: scriptName, Number: 1}, false)
}

// changeScript copies a saved game and makes it use a script, or none when it has no name. The script starts
// from the beginning. Everything else in the file stays exactly as it is.
func changeScript(from, to string, want usedScript, force bool) error {
	f, err := os.Open(from)
	if err != nil {
		return err
	}
	defer f.Close()
	head := make([]byte, 8)
	if _, err := io.ReadFull(f, head); err != nil {
		return err
	}
	var raw []byte
	switch string(head[:4]) {
	case "OTTN":
		raw, err = io.ReadAll(f)
	case "OTTZ":
		var z io.ReadCloser
		if z, err = zlib.NewReader(f); err == nil {
			raw, err = io.ReadAll(z)
		}
	case "OTTX":
		// The rest of the file after its own header is an ordinary xz stream.
		cmd := exec.Command("xz", "-dc")
		cmd.Stdin = f
		var msg bytes.Buffer
		cmd.Stderr = &msg
		if raw, err = cmd.Output(); err != nil {
			err = fmt.Errorf("xz: %w %s", err, msg.String())
		}
	default:
		err = errors.New("unknown format of the saved game")
	}
	if err != nil {
		return err
	}

	c := &cursor{b: raw}
	for {
		id := string(c.take(4))
		if c.err != nil {
			return c.err
		}
		if id == "\x00\x00\x00\x00" {
			return errors.New("the saved game has no game script data")
		}
		kind := c.u8()
		start := c.pos
		if id == "GSDT" && kind&0x0F == 3 {
			chunk, err := scriptChunk(c, want, force)
			if err != nil {
				return err
			}
			head = append([]byte("OTTZ"), head[4:]...)
			return writeSave(to, head, raw[:start], chunk, raw[c.pos:])
		}
		switch kind & 0x0F {
		case 0:
			n := c.take(3)
			c.take(kind>>4<<24 | int(n[0])<<16 | int(n[1])<<8 | int(n[2]))
		case 1, 2, 3, 4:
			for n := c.gamma(); n != 0 && c.err == nil; n = c.gamma() {
				c.take(n - 1)
			}
		default:
			return fmt.Errorf("unknown chunk type %d in %q", kind, id)
		}
	}
}

func writeSave(to string, head []byte, parts ...[]byte) error {
	f, err := os.CreateTemp(filepath.Dir(to), ".openttdadmin-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err := f.Write(head); err != nil {
		return err
	}
	z, _ := zlib.NewWriterLevel(f, zlib.BestSpeed)
	for _, p := range parts {
		if _, err := z.Write(p); err != nil {
			return err
		}
	}
	if err := z.Close(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), to)
}
