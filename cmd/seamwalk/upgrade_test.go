package main

import (
	"bytes"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/legacy"
)

// fixtureHome copies internal/legacy/testdata/v0.6.0 into a short temporary folder (unix socket paths have at most
// 108 bytes, and the old control socket lives under <home>/run) and points SEAMWALK_HOME at it.
func fixtureHome(t *testing.T) string {
	t.Helper()
	home, err := os.MkdirTemp("", "swk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	src := filepath.Join("..", "..", "internal", "legacy", "testdata", "v0.6.0")
	ents, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		b, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, e.Name()), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("SEAMWALK_HOME", home)
	return home
}

// snapshot reads every file in dir, so a test can tell whether anything changed.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		out[e.Name()] = string(b)
	}
	return out
}

func TestUpgradeSettingsRunsOnceThenStaysSilent(t *testing.T) {
	home := fixtureHome(t)
	var out bytes.Buffer
	if err := upgradeSettings(&out); err != nil {
		t.Fatal(err)
	}
	msg := out.String()
	want := "seamwalk: settings upgraded from seamwalk 0.6.\n" +
		"  Rewrote config.json and peers.json, renamed karte.json to map.json, removed old lock files; originals kept as *.v0.6.\n" // german-ok: old 0.6 file name
	if msg != want {
		t.Fatalf("first run said %q, want %q", msg, want)
	}
	if legacy.Pending(home) {
		t.Fatal("still pending after the upgrade")
	}
	for _, f := range []string{"config.json.v0.6", "peers.json.v0.6", "map.json"} {
		if _, err := os.Stat(filepath.Join(home, f)); err != nil {
			t.Errorf("%s missing: %v", f, err)
		}
	}
	if _, err := load(); err != nil {
		t.Fatalf("upgraded folder does not load: %v", err)
	}
	out.Reset()
	if err := upgradeSettings(&out); err != nil || out.Len() != 0 {
		t.Fatalf("second run: %v, said %q", err, out.String())
	}
}

func TestUpgradeSettingsWaitsForOldService(t *testing.T) {
	home := fixtureHome(t)
	run := filepath.Join(home, "run")
	if err := os.MkdirAll(run, 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", filepath.Join(run, legacy.OldSocket))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	before := snapshot(t, home)
	var out bytes.Buffer
	err = upgradeSettings(&out)
	if err == nil || !strings.Contains(err.Error(), "version 0.6 is still running") ||
		!strings.Contains(err.Error(), "systemctl --user restart seamwalk") {
		t.Fatalf("with an old service running: %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("said %q although nothing was upgraded", out.String())
	}
	after := snapshot(t, home)
	if len(after) != len(before) {
		t.Fatalf("files changed: %v → %v", keys(before), keys(after))
	}
	for k, v := range before {
		if after[k] != v {
			t.Errorf("%s changed", k)
		}
	}
	if !legacy.Pending(home) {
		t.Fatal("no longer pending although the old service is running")
	}
}

func keys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// TestUpgradeSettingsIgnoresOldSocketOnCurrentFolder: a folder that is already current starts normally, even when a
// stale 0.6 service still answers on the old socket (nothing to migrate, so nothing to wait for).
func TestUpgradeSettingsIgnoresOldSocketOnCurrentFolder(t *testing.T) {
	home, err := os.MkdirTemp("", "swk")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	t.Setenv("SEAMWALK_HOME", home)
	if err := config.Save(home, config.Default("machine-a")); err != nil {
		t.Fatal(err)
	}
	run := filepath.Join(home, "run")
	os.MkdirAll(run, 0o700)
	ln, err := net.Listen("unix", filepath.Join(run, legacy.OldSocket))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	var out bytes.Buffer
	if err := upgradeSettings(&out); err != nil || out.Len() != 0 {
		t.Fatalf("current folder: %v, said %q", err, out.String())
	}
}

// TestUpgradeSettingsNamesTheUpgradeInItsError: an error during the upgrade says that it came from the upgrade.
func TestUpgradeSettingsNamesTheUpgradeInItsError(t *testing.T) {
	home := fixtureHome(t)
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"name": `), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := upgradeSettings(&out)
	if err == nil || !strings.HasPrefix(err.Error(), "cannot upgrade the settings from 0.6: ") || !strings.Contains(err.Error(), "config.json") {
		t.Fatalf("err = %v", err)
	}
}

// A folder that only held old lock files gets no promise of *.v0.6 copies: nothing was rewritten.
func TestUpgradeSettingsPromisesNoCopyWithoutRewrite(t *testing.T) {
	home, err := os.MkdirTemp("", "swk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("SEAMWALK_HOME", home)
	if err := os.WriteFile(filepath.Join(home, "identitaet.sperre"), nil, 0o600); err != nil { // german-ok: old 0.6 lock file
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := upgradeSettings(&out); err != nil {
		t.Fatal(err)
	}
	msg := out.String()
	if !strings.HasSuffix(msg, "\n  Removed old lock files.\n") || strings.Contains(msg, legacy.BackupSuffix) {
		t.Fatalf("message %q", msg)
	}
}
