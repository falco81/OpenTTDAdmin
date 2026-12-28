package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestClientFor(t *testing.T) {
	home, cfg := t.TempDir(), &Config{WebDir: "/web", Renderer: "/renderer"}
	if c := cfg.clientFor(home, "99.1"); c.Version != clientVersion || c.Built || c.game != "/web/game" || c.renderer != "/renderer" {
		t.Errorf("%+v", c)
	}
	put := func(v, text string) {
		os.MkdirAll(filepath.Join(home, v), 0755)
		os.WriteFile(filepath.Join(home, v, "client.json"), []byte(text), 0644)
	}
	put("99.1", `{"version":"99.1","stamp":"a"}`)
	if c := cfg.clientFor(home, "99.1"); c.Version != "99.1" || !c.Built || c.game != filepath.Join(home, "99.1/game") {
		t.Errorf("%+v", c)
	}
	put(clientVersion, `{"version":"`+clientVersion+`"}`) // the one of the package is newer
	put("99.2", `{"version":"99.1"}`)
	for _, v := range []string{clientVersion, "99.2", "../99.1", ""} {
		if c := cfg.clientFor(home, v); c.Built {
			t.Errorf("%s: %+v", v, c)
		}
	}
}

func TestBuildSteps(t *testing.T) {
	sum := 0
	for _, s := range buildSteps {
		sum += s.part
	}
	if sum != 100 {
		t.Errorf("the steps have %d %%", sum)
	}
	home := t.TempDir()
	b := &clientBuild{job: &updateJob{Version: "99.1", path: clientState(home)}}
	b.step("map", 0.5)
	b.step("map", 0.2) // the bar never goes back
	if j := readUpdateJob(clientState(home)); j.Percent != 30 || j.State != "map" {
		t.Errorf("%+v", j)
	}
	b.step("live", 7)
	if b.job.Percent != 97 {
		t.Errorf("%+v", b.job)
	}
	for result, want := range map[string]string{"oom-kill": "cb_memory", "success": "cb_stopped", "timeout": "cb_slow", "exit-code": "update_interrupted"} {
		b.job.Error = ""
		b.job.set("live")
		os.MkdirAll(clientWork(home), 0755)
		endClientBuild(home, "99.1", result)
		if j := readUpdateJob(clientState(home)); j.State != "failed" || j.Error != want || isDir(clientWork(home)) {
			t.Errorf("%s: %+v", result, j)
		}
	}
	b.job.set("done")
	if endClientBuild(home, "99.1", "success"); readUpdateJob(clientState(home)).State != "done" {
		t.Error("a finished build was changed")
	}
}

func TestClientSourceParts(t *testing.T) {
	page, err := os.ReadFile("../client/shell.html")
	if err != nil || len(shellVersion.FindAll(page, -1)) != 1 {
		t.Fatal("the version is not in shell.html", err)
	}
	if s := string(shellVersion.ReplaceAll(page, []byte("${1}99.1${2}"))); !strings.Contains(s, "version_string: '99.1'") || !strings.Contains(s, "openttdConfigure") {
		t.Error("the version was not replaced")
	}
	if m := compilerVersion.FindSubmatch([]byte("# x\nFROM emscripten/emsdk:6.0.1\n\nRUN y")); m == nil || string(m[1]) != "6.0.1" {
		t.Error("the version of the compiler was not found")
	}
	if m := makePercent.FindStringSubmatch("[  7%] Building CXX object"); m == nil || m[1] != "7" {
		t.Error("percents of make were not read")
	}
	a, b := t.TempDir(), t.TempDir()
	for _, d := range []string{a, b} {
		os.MkdirAll(filepath.Join(d, "client"), 0755)
		os.WriteFile(filepath.Join(d, "client/x"), []byte("1"), 0644)
	}
	if sourceStamp(a) != sourceStamp(b) {
		t.Error("the same files have different stamps")
	}
	if os.WriteFile(filepath.Join(b, "client/x"), []byte("2"), 0644); sourceStamp(a) == sourceStamp(b) {
		t.Error("a change was not noticed")
	}
}

func TestBuildCommand(t *testing.T) {
	b := &clientBuild{job: &updateJob{}, env: os.Environ()}
	run := func(script string, each func(string)) error {
		return b.command(context.Background(), "cb_compile", exec.CommandContext(context.Background(), "sh", "-c", script), each)
	}
	n := 0
	if err := run("echo a; echo b", func(string) { n++ }); err != nil || n != 2 {
		t.Error(err, n)
	}
	err, _ := run("echo what is wrong; exit 3", nil).(*updateError)
	if err == nil || err.code != "cb_compile" || !strings.Contains(err.detail, "what is wrong") {
		t.Errorf("%v", err)
	}
}
