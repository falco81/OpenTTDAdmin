package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const testGeo = "1.0.1.0,1.0.3.255,CN\n1.0.0.0,1.0.0.255,AU\n\"5.1.0.0\",\"5.1.255.255\",\"CZ\"\nx,y,CZ\n9.0.0.0,9.0.0.9,-\n255.255.255.0,255.255.255.255,US\n2001:200::,2001:200:ffff:ffff:ffff:ffff:ffff:ffff,JP\n2a00:1028::,2a00:1028:ffff:ffff:ffff:ffff:ffff:ffff,CZ\n"

func TestCountries(t *testing.T) {
	g, err := readGeo(strings.NewReader(testGeo))
	if err != nil || len(g.v4) != 4 || len(g.v6) != 2 {
		t.Fatal(err, len(g.v4), len(g.v6))
	}
	for ip, want := range map[string]string{
		"1.0.0.0": "AU", "1.0.0.255": "AU", "1.0.1.0": "CN", "1.0.3.255": "CN", "1.0.4.0": "", "0.255.255.255": "", "5.1.7.7": "CZ", "9.0.0.1": "", "255.255.255.255": "US",
		"2001:200::": "JP", "2001:201::": "", "2a00:1028:1::5": "CZ", "[2a00:1028::1]": "CZ", "::ffff:5.1.0.1": "CZ", "::1": "", "ffff::1": "", "player": "", "": "",
	} {
		if got := g.find(ip); got != want {
			t.Errorf("%s is in %q instead of %q", ip, got, want)
		}
	}
	if (*geoTable)(nil).find("5.1.0.1") != "" {
		t.Error("a country without a database")
	}
}

func TestLocalAddress(t *testing.T) {
	for ip, want := range map[string]bool{"192.168.40.12": true, "10.0.0.1": true, "172.16.1.1": true, "127.0.0.1": true, "::1": true, "fd00::5": true, "fe80::1": true, "::ffff:192.168.1.1": true, "172.32.0.1": false, "8.8.8.8": false, "2a00::1": false, "": false} {
		if localAddress(ip) != want {
			t.Errorf("%q: %v", ip, !want)
		}
	}
}

func TestGeoDownload(t *testing.T) {
	oldDir, oldSource := geoDir, geoSource
	defer func() { geoDir, geoSource = oldDir, oldSource }()
	geoDir = t.TempDir()
	data, sum, files := testGeo, "", 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/checksum/user-country.csv.sha256":
			fmt.Fprintf(w, "%s  user-country.csv\n", sum)
		case "/latest/user-country.csv":
			files++
			fmt.Fprint(w, data)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	geoSource = srv.URL
	good := func() { sum = fmt.Sprintf("%X", sha256.Sum256([]byte(data))) }
	good()
	g := &geo{min: 2}
	have, err := g.download(context.Background(), "")
	if err != nil || g.get().find("5.1.0.1") != "CZ" {
		t.Fatal(err)
	}
	if _, err := g.download(context.Background(), have); err != nil || files != 1 {
		t.Errorf("the same database was downloaded again: %v, %d", err, files)
	}
	code := func(err error) string {
		var u *updateError
		errors.As(err, &u)
		return u.code
	}
	data = "5.1.0.0,5.1.255.255,SK\n"
	if _, err := g.download(context.Background(), have); err != nil && code(err) != "geo_damaged" {
		t.Error(err)
	}
	sum = strings.Repeat("0", 64)
	if _, err := g.download(context.Background(), have); err == nil || code(err) != "geo_damaged" {
		t.Error("a wrong checksum was accepted")
	}
	good()
	if _, err := g.download(context.Background(), have); err == nil || code(err) != "geo_damaged" {
		t.Error("an incomplete database was accepted")
	}
	again := &geo{min: 2}
	if again.load(); again.get().find("5.1.0.1") != "CZ" {
		t.Error("the stored database was lost")
	}
}

func TestGeoPlan(t *testing.T) {
	p := &checkPlan{Every: "week", Day: 1, Time: "04:30"}
	now := time.Date(2027, 1, 6, 12, 0, 0, 0, time.UTC)
	if !p.due(now, nil) || p.due(now, &found{Time: now.Add(-time.Hour)}) || p.due(now, &found{Time: now.Add(-time.Minute), Error: "x"}) || !p.due(now, &found{Time: now.Add(-9 * 24 * time.Hour)}) {
		t.Error("the plan is wrong")
	}
}
