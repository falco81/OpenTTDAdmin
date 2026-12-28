package main

import (
	"os"
	"strings"
	"testing"
)

func TestMissingPictures(t *testing.T) {
	old := modPictures
	modPictures = t.TempDir()
	defer func() { modPictures = old }()
	sum := func(c string) string { return strings.Repeat(c, 32) }
	item := func(c string, size uint32) *catalogueItem {
		return &catalogueItem{ID: "0000000" + c, MD5: sum(c), Name: c, Size: size}
	}
	list := []*catalogueItem{item("A", 5<<20), item("B", 9), item("C", 7), item("D", 1)}
	os.WriteFile(picturePath(list[1].key(), "-s.png"), nil, 0600)
	os.WriteFile(picturePath("0000000C|"+sum("0"), "-s.png"), nil, 0600) // an older version
	os.WriteFile(picturePath(list[3].key(), noPicture), nil, 0600)
	for _, x := range []struct {
		o    pictureOptions
		want string
	}{{pictureOptions{Limit: 3, Again: false}, "C"}, {pictureOptions{Limit: 0, Again: false}, "CA"}, {pictureOptions{Limit: 0, Again: true}, "DCA"}} {
		got := ""
		for _, c := range missingPictures(list, pictureFiles(), x.o) {
			got += c.Name
		}
		if got != x.want {
			t.Errorf("%+v: %s, want %s", x.o, got, x.want)
		}
	}
}
