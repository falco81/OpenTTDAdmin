package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

type entry struct {
	name, body string
	kind       byte
}

func archive(t *testing.T, files ...entry) []byte {
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	w := tar.NewWriter(z)
	for _, f := range files {
		h := &tar.Header{Name: f.name, Typeflag: f.kind, Mode: 0644, Linkname: "/etc/passwd"}
		if f.kind == tar.TypeReg {
			h.Size, h.Linkname = int64(len(f.body)), ""
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if f.kind == tar.TypeReg {
			w.Write([]byte(f.body))
		}
	}
	w.Close()
	z.Close()
	return b.Bytes()
}

// testRepository serves one signed release and lets a test change files afterwards.
func testRepository(t *testing.T, v string, pkg []byte) (map[string][]byte, string, ed25519.PrivateKey) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	oldKey, oldClient, oldVersion := releaseKey, updateClient.Transport, version
	files := map[string][]byte{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if b, ok := files[r.URL.Path]; ok {
			w.Write(b)
			return
		}
		http.NotFound(w, r)
	}))
	releaseKey, updateClient.Transport, version = pub, srv.Client().Transport, "1.2.0"
	t.Cleanup(func() { srv.Close(); releaseKey, updateClient.Transport, version = oldKey, oldClient, oldVersion })
	sum := sha256.Sum256(pkg)
	list, _ := json.Marshal(map[string]any{"releases": []Release{
		{Version: v, Size: int64(len(pkg)), SHA256: hex.EncodeToString(sum[:])}, {Version: "1.1.0", Size: 5}, {Version: "1.2.0", Size: 5}, {Version: "1.10.0", Size: 5}, {Version: "bad", Size: 5}}})
	files["/releases.json"], _ = json.Marshal(map[string]any{"signed": string(list), "signature": ed25519.Sign(priv, list)})
	files["/OpenTTDAdmin-"+v+".tar.gz"] = pkg
	files["/OpenTTDAdmin-"+v+".tar.gz.sig"] = ed25519.Sign(priv, pkg)
	return files, srv.URL, priv
}

func code(err error) string {
	var u *updateError
	if errors.As(err, &u) {
		return u.code
	}
	return ""
}

func TestUpdateSignatures(t *testing.T) {
	ctx := context.Background()
	files, base, _ := testRepository(t, "1.3.0", []byte("package"))
	all, err := fetchReleases(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	list := newerReleases(all)
	if len(list) != 2 || list[0].Version != "1.10.0" || list[1].Version != "1.3.0" {
		t.Fatalf("offered: %+v", list)
	}
	rel := list[1]
	if _, err := fetchPackage(ctx, base, rel); err != nil {
		t.Fatal(err)
	}
	// A changed package, a signature by another key and a missing signature.
	name := "/OpenTTDAdmin-1.3.0.tar.gz"
	files[name] = []byte("pAckage")
	if _, err := fetchPackage(ctx, base, rel); code(err) != "update_signature" {
		t.Fatal(err)
	}
	files[name] = []byte("package")
	_, other, _ := ed25519.GenerateKey(nil)
	sig := files[name+".sig"]
	files[name+".sig"] = ed25519.Sign(other, []byte("package"))
	if _, err := fetchPackage(ctx, base, rel); code(err) != "update_signature" {
		t.Fatal(err)
	}
	delete(files, name+".sig")
	if _, err := fetchPackage(ctx, base, rel); code(err) != "update_unreachable" {
		t.Fatal(err)
	}
	// Another genuine package in place of the announced one.
	files[name+".sig"] = sig
	rel.SHA256 = "00"
	if _, err := fetchPackage(ctx, base, rel); code(err) != "update_damaged" {
		t.Fatal(err)
	}
	files["/releases.json"] = bytes.Replace(files["/releases.json"], []byte("1.10.0"), []byte("1.11.0"), 1)
	if _, err := fetchReleases(ctx, base); code(err) != "update_signature" {
		t.Fatal(err)
	}
	files["/releases.json"] = []byte("<html>")
	if _, err := fetchReleases(ctx, base); code(err) != "update_index" {
		t.Fatal(err)
	}
}

func TestUnpack(t *testing.T) {
	for _, bad := range []entry{{"../x", "a", tar.TypeReg}, {"/x", "a", tar.TypeReg}, {"P/../../x", "a", tar.TypeReg}, {"other/x", "a", tar.TypeReg}, {"P/link", "", tar.TypeSymlink}, {"P/hard", "", tar.TypeLink}, {"P/dev", "", tar.TypeChar}} {
		if unpack(archive(t, bad), "P", t.TempDir()) == nil {
			t.Errorf("%q must be refused", bad.name)
		}
	}
}

func TestVerifyFiles(t *testing.T) {
	_, _, priv := testRepository(t, "1.3.0", nil)
	sum := sha256.Sum256([]byte("hello"))
	list := hex.EncodeToString(sum[:]) + "  ./a/b\n"
	dir := t.TempDir()
	if err := unpack(archive(t, entry{"P/a/b", "hello", tar.TypeReg}, entry{"P/SHA256SUMS", list, tar.TypeReg}, entry{"P/SHA256SUMS.sig", string(ed25519.Sign(priv, []byte(list))), tar.TypeReg}), "P", dir); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "P")
	if err := verifyFiles(p); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(p, "extra"), nil, 0644)
	if code(verifyFiles(p)) != "update_damaged" {
		t.Error("a file that is not on the list must be refused")
	}
	os.Remove(filepath.Join(p, "extra"))
	os.WriteFile(filepath.Join(p, "SHA256SUMS"), []byte(list+"\n"), 0644)
	if code(verifyFiles(p)) != "update_signature" {
		t.Error("a changed list must be refused")
	}
	os.WriteFile(filepath.Join(p, "SHA256SUMS"), []byte(list), 0644)
	os.Remove(filepath.Join(p, "a/b"))
	if code(verifyFiles(p)) != "update_damaged" {
		t.Error("a missing file must be noticed")
	}
}

func TestUpdateURL(t *testing.T) {
	for _, s := range []string{"", "http://x/y", "https://", "file:///etc", "https://a:b@x/y", "https://x/y?z=1"} {
		if _, ok := cleanUpdateURL(s); ok {
			t.Errorf("%q must be refused", s)
		}
	}
	if u, ok := cleanUpdateURL(" " + defaultUpdateURL + "/ "); !ok || u != defaultUpdateURL {
		t.Error(u)
	}
}
