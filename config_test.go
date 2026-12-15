package main

import "testing"

func TestMigration(t *testing.T) {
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
