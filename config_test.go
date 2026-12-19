package main

import (
	"maps"
	"os"
	"path/filepath"
	"testing"
)

func TestMigration(t *testing.T) {
	t.Setenv("HMCK_V2_ROOT", "")
	dir := t.TempDir()
	t.Setenv("USERPROFILE", dir)
	t.Setenv("HOME", dir)
	tr := &Tracker{}
	p, err := tr.LoadSettings("x", "y")
	if err != nil || p.Codex != "x" {
		t.Fatal(p, err)
	}
	p.Claude = "updated"
	if err = tr.SaveSettings(p); err != nil {
		t.Fatal(err)
	}
	if v, err := tr.LoadSettings("old", "old"); err != nil || v != p {
		t.Fatal(v, err)
	}
}

func TestV2Profile(t *testing.T) {
	home := isolatedInventory(t)
	t.Setenv("LOCALAPPDATA", home)
	t.Setenv("XDG_CACHE_HOME", home)
	t.Setenv("HMCK_DISABLE_STATS_INDEX", "")
	legacy := filepath.Join(home, ".config", "hmck", "skill-stats")
	fixtureFile(t, legacy, "settings.json", `{"Codex":"old"}`)
	fixtureFile(t, legacy, "owned-repository.json", `{"Repository":"old/repo"}`)
	before := treeState(t, legacy)
	root := filepath.Join(home, "独立配置")
	t.Setenv("HMCK_V2_ROOT", root)
	dir := filepath.Join(root, "skill-stats")
	tr := newTracker()
	if p, err := tr.LoadSettings("webview", "legacy"); err != nil || p != (Preferences{Theme: "system"}) {
		t.Fatal(p, err)
	}
	if binding, err := tr.OwnedBinding(); err != nil || binding != "" {
		t.Fatal(binding, err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("loading created a profile")
	}
	want := Preferences{Theme: "dark", Codex: filepath.Join(home, "data")}
	if err := tr.SaveSettings(want); err != nil {
		t.Fatal(err)
	}
	file, err := ownedBindingFile()
	if err != nil || file != filepath.Join(dir, "owned-repository.json") {
		t.Fatal(file, err)
	}
	if err := store(file, ownedBinding{"demo/repo"}, false); err != nil {
		t.Fatal(err)
	}
	if binding, err := tr.OwnedBinding(); err != nil || binding != "demo/repo" {
		t.Fatal(binding, err)
	}
	if p, err := newTracker().LoadSettings("webview", "legacy"); err != nil || p != want {
		t.Fatal(p, err)
	}
	writeLog(t, want.Codex, "sessions", "test", cxLog)
	if got := tr.Scan(want.Codex, home, home); got.Failed != 0 || got.Sessions != 1 {
		t.Fatal(got)
	}
	if _, err := os.Stat(filepath.Join(dir, "scan-v2.sqlite")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HMCK_DISABLE_STATS_INDEX", "1")
	if newTracker().indexPath != "" {
		t.Fatal("disabled index")
	}
	t.Setenv("HMCK_DISABLE_STATS_INDEX", "")
	for _, bad := range []string{"relative", filepath.Join(home, "linked")} {
		if filepath.IsAbs(bad) {
			linkDir(t, legacy, filepath.Join(bad, "skill-stats"))
		}
		t.Setenv("HMCK_V2_ROOT", bad)
		if _, err := tr.LoadSettings("", ""); err == nil {
			t.Fatal("read through invalid profile")
		}
		if err := tr.SaveSettings(want); err == nil || newTracker().indexPath != "" {
			t.Fatal("did not fail closed")
		}
	}
	if !maps.Equal(before, treeState(t, legacy)) {
		t.Fatal("modified legacy profile")
	}
}
