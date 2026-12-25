package main

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestParseFPS(t *testing.T) {
	v := figures{}
	rate, expected := parseFPS([]string{
		"Based on num. data points: 64 128 512",
		"Game loop rate: 18.52fps  (expected: 37.04fps)",
		"Game loop times: 50.10ms  51.20ms  52.30ms",
		"  GL train ticks times: 30.00ms  31.00ms  32.50ms",
		"AI/GS scripts total times: 0.10ms  0.20ms  0.30ms",
		"  AI 1 Some times: 1.00ms  1.00ms  1.00ms",
	}, v)
	if rate != 18.52 || expected != 37.04 || v["speed"] != 50 || v["tick"] != 52.3 || v["t_train"] != 32.5 || v["t_script"] != 0.3 || len(v) != 4 {
		t.Fatal(rate, expected, v)
	}
}

func TestOwnQuestions(t *testing.T) {
	in := "a\n2026 dbg: [net:3] [admin] Rcon command from 'OpenTTDAdmin' (1.5.0): fps\nb Rcon command from 'OpenTTDAdmin' (1.5.0): fps_wnd\nc\n"
	if out := ownQuestions.ReplaceAllString(in, ""); out != "a\nb Rcon command from 'OpenTTDAdmin' (1.5.0): fps_wnd\nc\n" {
		t.Fatal(out)
	}
}

func TestMinute(t *testing.T) {
	m := newMinute(time.Now())
	m.add(figures{"cpu": 10, "speed": 100})
	m.add(figures{"cpu": 30, "speed": 60})
	m.add(figures{"cpu": 20})
	want := map[string]any{"cpu": 20.0, "cpu_max": 30.0, "speed": 80.0, "speed_min": 60.0, "tick": nil, "tick_max": nil}
	for i, x := range m.row() {
		if w, ok := want[statusColumns[i]]; ok && w != x {
			t.Errorf("%s = %v, want %v", statusColumns[i], x, w)
		}
	}
}

func TestStatusTable(t *testing.T) {
	all := ""
	for _, m := range migrations {
		all += strings.Join(m, "\n")
	}
	for _, c := range statusColumns {
		if !strings.Contains(all, "\t"+c+" FLOAT NULL") && !strings.Contains(all, "\t"+c+" DOUBLE NULL") {
			t.Errorf("no column %s", c)
		}
	}
}

func TestReadProcess(t *testing.T) {
	p, ok := readProcess(os.Getpid())
	if !ok || p.memory < 1<<20 || p.threads < 1 {
		t.Fatal(p, ok)
	}
	if c, boot := readCPU(); len(c) < 2 || c[0].total <= 0 || boot == 0 {
		t.Fatal(c, boot)
	}
}
