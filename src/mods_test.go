package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/hex"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestModsInConfig(t *testing.T) {
	list := []gameMod{{ID: "54535431", MD5: strings.Repeat("AB", 16), File: "a set/bus.grf", Params: []uint32{100, 1}}, {ID: "54535432", MD5: strings.Repeat("0C", 16), File: "x.grf"}}
	for _, cfg := range []string{"[misc]\na = 1\n\n[newgrf]\n54535439|" + strings.Repeat("00", 16) + "|old.grf = 1\n\n[newgrf-static]\nkeep = \n", "[misc]\na = 1\n"} {
		out := withMods([]byte(cfg), list)
		got := configMods(out)
		if len(got) != 2 || got[0].File != "a set/bus.grf" || got[0].Params[0] != 100 || got[1].ID != "54535432" || len(got[1].Params) != 0 {
			t.Fatalf("%q: %+v", out, got)
		}
		if !bytes.Contains(out, []byte("a = 1")) || strings.Contains(cfg, "keep") != bytes.Contains(out, []byte("[newgrf-static]\nkeep")) {
			t.Fatalf("something else was lost: %q", out)
		}
		if len(configMods(withMods(out, nil))) != 0 {
			t.Fatal("the list was not emptied")
		}
	}
}

func tarOf(name string, kind byte) []byte {
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	w.WriteHeader(&tar.Header{Name: name, Typeflag: kind, Size: 3, Mode: 0644, Linkname: ""})
	if kind == tar.TypeReg {
		w.Write([]byte("abc"))
	}
	w.Close()
	return b.Bytes()
}

func TestCheckTar(t *testing.T) {
	for name, ok := range map[string]bool{"set/a.grf": true, "../a.grf": false, "/etc/a.grf": false, "set/readme.txt": false} {
		p := filepath.Join(t.TempDir(), "x.tar")
		os.WriteFile(p, tarOf(name, tar.TypeReg), 0600)
		if (checkTar(p, []string{".grf"}) == nil) != ok {
			t.Error(name, checkTar(p, []string{".grf"}))
		}
	}
	for in, out := range map[string]string{"../../x": "_.._x", "Set-1.2": "Set-1.2", "a/b\\c": "a_b_c"} {
		if safeModName(in) != out {
			t.Error(in, safeModName(in))
		}
	}
}

// The catalogue is played by a small server that knows one mod.
func TestCatalogue(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	old := catalogueAddr
	catalogueAddr = l.Addr().String()
	defer func() { catalogueAddr = old }()
	sum := bytes.Repeat([]byte{7}, 16)
	info := func() *writer {
		return pkt(4).u8(2).u32(77).u32(10).str("Bus set").str("1.0").str("").str("first\nsecond").raw([]byte{4, 3, 2, 1}).raw(sum).u8(1).u32(78).u8(1).str("bus")
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				s := &contentServer{c, nil}
				for {
					var h [3]byte
					if _, err := io.ReadFull(c, h[:]); err != nil {
						return
					}
					io.CopyN(io.Discard, c, int64(binary.LittleEndian.Uint16(h[:]))-3)
					switch h[2] {
					case 0, 1:
						s.ask(info())
					case 5:
						var z bytes.Buffer
						g := gzip.NewWriter(&z)
						g.Write(tarOf("set/a.grf", tar.TypeReg))
						g.Close()
						s.ask(pkt(6).u8(2).u32(77).u32(uint32(z.Len())).str("../Bus_set-1.0"))
						s.ask(pkt(6).raw(z.Bytes()))
						s.ask(pkt(6))
					}
				}
			}()
		}
	}()
	ctx := context.Background()
	list, err := listContent(ctx, contentNewGRF, "16.0")
	if err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	i := list[0]
	if i.ID != "01020304" || i.MD5 != strings.ToUpper(hex.EncodeToString(sum)) || i.Text != "first\nsecond" || len(i.Needs) != 1 || i.Tags[0] != "bus" {
		t.Fatalf("%+v", i)
	}
	dir := t.TempDir()
	p, err := fetchContent(ctx, i, dir)
	if err != nil || filepath.Dir(p) != dir || filepath.Base(p) != "_Bus_set-1.0.tar" {
		t.Fatal(p, err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 {
		t.Fatal("temporary files were left behind")
	}
}

func TestActiveMods(t *testing.T) {
	// The answer of a real server with one mod.
	b, _ := hex.DecodeString("5d000607830900000000000001ffffffff000131545354907fd00ccc567bb8eda5f5a9de4eb3b9546573742042757320536574002ede0a001fde0a000f0019556e6e616d6564")
	b = append(b, make([]byte, 0x5d-len(b))...)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	// OpenTTD 15 has IDs in the other order.
	old := bytes.Clone(b)
	copy(old[bytes.Index(old, []byte("1TST")):], "TST1")
	copy(old[bytes.Index(old, []byte("Unnamed"))+8:], "15.3")
	go func() {
		for _, x := range [][]byte{b, old} {
			if c, err := l.Accept(); err == nil {
				defer c.Close()
				c.Write(x)
			}
		}
	}()
	if m, err := activeMods(context.Background(), l.Addr().String()); err != nil || m[0].ID != "54535431" {
		t.Fatal(m, err)
	}
	m, err := activeMods(context.Background(), l.Addr().String())
	if err != nil || len(m) != 1 || m[0].key() != "54535431|907FD00CCC567BB8EDA5F5A9DE4EB3B9" || m[0].Name != "Test Bus Set" {
		t.Fatal(m, err)
	}
}

func TestStartParams(t *testing.T) {
	def, kept := []uint32{1, 2}, []uint32{7}
	for i, x := range []struct {
		now, kept []uint32
		fresh     bool
		want      []uint32
	}{
		{nil, nil, false, def}, {nil, []uint32{}, false, def}, {nil, kept, true, kept},
		{[]uint32{}, nil, true, def}, {[]uint32{}, kept, false, []uint32{}}, {[]uint32{0}, kept, true, []uint32{0}},
	} {
		if got := startParams(x.now, x.kept, def, x.fresh); !slices.Equal(got, x.want) {
			t.Errorf("%d: %v, want %v", i, got, x.want)
		}
	}
}
