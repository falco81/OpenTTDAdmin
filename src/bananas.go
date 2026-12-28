package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// BaNaNaS, the official catalogue of add-ons for OpenTTD. The server of the project is asked with
// the same protocol that the game uses.

var catalogueAddr = "content.openttd.org:3978"

const (
	contentNewGRF  = 2
	maxModDownload = 1 << 30
)

// catalogueItem is one mod in the catalogue. UID and MD5 are the same as in the file.
type catalogueItem struct {
	Type    string   `json:"type"`
	Content uint32   `json:"content"` // number for the download
	Size    uint32   `json:"size"`
	Name    string   `json:"name"`
	Version string   `json:"version"`
	URL     string   `json:"url"`
	Text    string   `json:"text"`
	ID      string   `json:"id"`
	MD5     string   `json:"md5"`
	Needs   []uint32 `json:"-"`
	Tags    []string `json:"tags"`
	Kind    string   `json:"kind"`
	Regions []string `json:"regions"`
	Old     bool     `json:"old"`
	Does    []string `json:"does,omitempty"` // vehicles that a computer player uses
	kind    int
	rank    int // place among well-known mods
}

func (c *catalogueItem) key() string { return c.ID + "|" + c.MD5 }

type contentServer struct {
	net.Conn
	in *bufio.Reader
}

func dialContent(ctx context.Context) (*contentServer, error) {
	d := net.Dialer{Timeout: 10 * time.Second}
	c, err := d.DialContext(ctx, "tcp", catalogueAddr)
	if err != nil {
		return nil, err
	}
	context.AfterFunc(ctx, func() { c.Close() })
	return &contentServer{c, bufio.NewReader(c)}, nil
}

func (c *contentServer) ask(w *writer) error {
	b := binary.LittleEndian.AppendUint16(nil, uint16(len(w.b)+2))
	c.SetWriteDeadline(time.Now().Add(20 * time.Second))
	_, err := c.Write(append(b, w.b...))
	return err
}

// answer reads one packet and returns its type and content.
func (c *contentServer) answer(wait time.Duration) (int, *reader, error) {
	c.SetReadDeadline(time.Now().Add(wait))
	var head [3]byte
	if _, err := io.ReadFull(c.in, head[:]); err != nil {
		return 0, nil, err
	}
	n := int(binary.LittleEndian.Uint16(head[:]))
	if n < 3 {
		return 0, nil, errContent
	}
	b := make([]byte, n-3)
	_, err := io.ReadFull(c.in, b)
	return int(head[2]), &reader{b: b}, err
}

var errContent = errors.New("bad answer of the catalogue")

// swapped turns an ID around, the protocol has it in the other order than files.
func swapped(b []byte) []byte { return []byte{b[3], b[2], b[1], b[0]} }

func readItem(r *reader) (*catalogueItem, error) {
	c := &catalogueItem{kind: r.u8(), Tags: []string{}}
	c.Content, c.Size = r.u32(), r.u32()
	c.Name, c.Version, c.URL = r.str(), r.str(), r.str()
	if i := bytes.IndexByte(r.b, 0); i >= 0 {
		lines := strings.Split(string(r.take(i)), "\n")
		for i := range lines {
			lines[i] = cleanText(lines[i])
		}
		c.Text = strings.TrimSpace(strings.Join(lines, "\n"))
	}
	r.take(1)
	id := r.take(4)
	if k := kindNumber(c.kind); k != nil {
		c.Type = k.name
	}
	c.ID = strings.ToUpper(hex.EncodeToString(swapped(id)))
	c.MD5 = strings.ToUpper(hex.EncodeToString(r.take(16)))
	for range r.u8() {
		c.Needs = append(c.Needs, r.u32())
	}
	for range r.u8() {
		c.Tags = append(c.Tags, r.str())
	}
	if r.bad {
		return nil, errContent
	}
	c.sortOut()
	return c, nil
}

// listContent loads the whole list of one type of content for a version of the game.
func listContent(ctx context.Context, kind int, version string) ([]*catalogueItem, error) {
	c, err := dialContent(ctx)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	if err := c.ask(pkt(0).u8(kind).u32(0xffffffff).u8(1).str("vanilla").str(version)); err != nil {
		return nil, err
	}
	out := []*catalogueItem{}
	for {
		wait := 5 * time.Second
		if len(out) == 0 {
			wait = 20 * time.Second
		}
		t, r, err := c.answer(wait)
		var slow net.Error
		if err != nil {
			if len(out) > 0 && errors.As(err, &slow) && slow.Timeout() {
				return out, nil
			}
			return nil, err
		}
		if t != 4 {
			continue
		}
		i, err := readItem(r)
		if err != nil {
			return nil, err
		}
		if len(out) > 0 && i.Content == out[0].Content {
			return out, nil
		}
		out = append(out, i)
		if len(out) == 1 {
			// The list has no end mark. The answer to this question comes after it.
			if err := c.ask(pkt(1).u16(1).u32(i.Content)); err != nil {
				return nil, err
			}
		}
	}
}

// contentInfo asks for single items. Unknown ones are missing in the answer.
func contentInfo(ctx context.Context, ids []uint32) (out []*catalogueItem, err error) {
	c, err := dialContent(ctx)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	w := pkt(1).u16(len(ids))
	for _, id := range ids {
		w.u32(id)
	}
	if err := c.ask(w); err != nil {
		return nil, err
	}
	for len(out) < len(ids) {
		t, r, err := c.answer(6 * time.Second)
		if err != nil {
			var slow net.Error
			if errors.As(err, &slow) && slow.Timeout() {
				break
			}
			return nil, err
		}
		if t == 4 {
			i, err := readItem(r)
			if err != nil {
				return nil, err
			}
			out = append(out, i)
		}
	}
	return out, nil
}

// knownContent tells which of the files the catalogue has, old versions included.
func knownContent(ctx context.Context, files []*modFile) (map[string]bool, error) {
	out := map[string]bool{}
	for len(files) > 0 {
		part := files[:min(len(files), 50)]
		files = files[len(part):]
		c, err := dialContent(ctx)
		if err != nil {
			return nil, err
		}
		w := pkt(3).u8(len(part))
		for _, f := range part {
			id, _ := hex.DecodeString(f.ID)
			sum, _ := hex.DecodeString(f.MD5)
			w.u8(contentNewGRF).raw(swapped(id)).raw(sum)
		}
		err = c.ask(w)
		for n := 0; err == nil && n < len(part); n++ {
			var t int
			var r *reader
			if t, r, err = c.answer(4 * time.Second); err == nil && t == 4 {
				if i, e := readItem(r); e == nil {
					out[i.key()] = true
				}
			}
		}
		c.Close()
		var slow net.Error
		if err != nil && !(errors.As(err, &slow) && slow.Timeout()) {
			return nil, err
		}
	}
	return out, nil
}

// fetchContent downloads one item as an unpacked tar file into dir and returns its path.
func fetchContent(ctx context.Context, i *catalogueItem, dir string) (string, error) {
	c, err := dialContent(ctx)
	if err != nil {
		return "", err
	}
	defer c.Close()
	if err := c.ask(pkt(5).u16(1).u32(i.Content)); err != nil {
		return "", err
	}
	pr, pw := io.Pipe()
	defer pr.Close()
	name := make(chan string, 1)
	go func() {
		first := true
		for {
			t, r, err := c.answer(30 * time.Second)
			if err != nil {
				pw.CloseWithError(fmt.Errorf("download of %s: %w", i.Name, err))
				return
			}
			if t != 6 {
				continue
			}
			if first {
				first = false
				r.u8()
				id := r.u32()
				r.u32()
				n := r.str()
				if r.bad || id != i.Content {
					pw.CloseWithError(errContent)
					return
				}
				name <- n
				continue
			}
			if len(r.b) == 0 {
				pw.Close()
				return
			}
			if _, err := pw.Write(r.b); err != nil {
				return
			}
		}
	}()
	f, err := os.CreateTemp(dir, ".openttdadmin-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	z, err := gzip.NewReader(pr)
	if err != nil {
		return "", err
	}
	n, err := io.Copy(f, io.LimitReader(z, maxModDownload+1))
	if err != nil {
		return "", err
	}
	if n > maxModDownload {
		return "", codeError("mod_big")
	}
	if err := checkTar(f.Name(), kindNamed(i.Type).holds); err != nil {
		return "", err
	}
	to := filepath.Join(dir, safeModName(<-name)+".tar")
	os.Chmod(f.Name(), 0644)
	return to, os.Rename(f.Name(), to)
}

// safeModName leaves only characters that are harmless in a file name.
func safeModName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_.+", r) {
			return r
		}
		return '_'
	}, s)
	s = strings.TrimLeft(s, ".")
	return s[:min(len(s), 120)]
}

// checkTar accepts only an archive with plain files inside it, at least one of them with such an end of its name.
func checkTar(p string, holds []string) error {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	found := false
	for t := tar.NewReader(f); ; {
		h, err := t.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return codeError("not_a_mod")
		}
		if h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeDir || !filepath.IsLocal(filepath.FromSlash(h.Name)) {
			return codeError("not_a_mod")
		}
		found = found || endsWith(h.Name, holds)
	}
	if !found {
		return codeError("not_a_mod")
	}
	return nil
}

// isGRF recognizes both formats of the files.
func isGRF(b []byte) bool {
	return bytes.HasPrefix(b, []byte("\x00\x00GRF\x82\r\n\x1a\n")) || len(b) > 7 && b[0] == 4 && b[1] == 0 && b[2] == 0xff
}
