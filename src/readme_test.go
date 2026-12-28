package main

import (
	"archive/tar"
	"os"
	"path/filepath"
	"testing"
)

func TestReadme(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.tar")
	f, _ := os.Create(p)
	z := tar.NewWriter(f)
	for _, x := range [][2]string{{"Set-1/docs/readme.txt", "deep"}, {"Set-1/readme_de.txt", "deutsch"}, {"Set-1/readme.txt", "\ufeffVlaky\r\npro \x01hru"}, {"Set-1/changelog.txt", "new"}} {
		z.WriteHeader(&tar.Header{Name: x[0], Typeflag: tar.TypeReg, Size: int64(len(x[1])), Mode: 0600})
		z.Write([]byte(x[1]))
	}
	z.Close()
	f.Close()
	if s, err := readReadme(p); err != nil || s != "Vlaky\npro hru" {
		t.Errorf("%q %v", s, err)
	}
	if s := plainText([]byte("gr\xfcn")); s != "grün" {
		t.Error(s)
	}
	os.WriteFile(p, []byte("not a package"), 0600)
	if s, err := readReadme(p); err != nil || s != "" {
		t.Errorf("%q %v", s, err)
	}
}
