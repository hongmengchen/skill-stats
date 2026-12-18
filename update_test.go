//go:build !plugin

package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleaseNotesBoundToCheckedTag(t *testing.T) {
	u := Updater{pending: update{tag: "v2.0.0"}, notes: "改进"}
	if u.Notes("v2.0.0") != "改进" || u.Notes("v2.1.0") != "" {
		t.Fatal("wrong version")
	}
}

func TestReleaseSelection(t *testing.T) {
	var r release
	data := fmt.Sprintf(`{"tag_name":"v0.1.10","assets":[{"name":"skill-stats.exe","digest":"sha256:%x","size":3}]}`, sha256.Sum256([]byte("exe")))
	if err := json.Unmarshal([]byte(data), &r); err != nil {
		t.Fatal(err)
	}
	next, err := r.candidate("v0.1.9")
	if err != nil || next.tag != "v0.1.10" {
		t.Fatal(next, err)
	}
	for _, v := range []string{"v0.1.10", "v0.2.0", "v1.0.0"} {
		if result, err := r.candidate(v); err != nil || result.tag != "" {
			t.Fatal(v, result, err)
		}
	}
	r.Assets[0].Digest = ""
	if _, err := r.candidate("v0.1.0"); err == nil {
		t.Fatal("missing digest accepted")
	}
	r.Assets[0].Digest = "sha256:" + next.digest
	for _, tag := range []string{"v0.2.0-rc.1", "v0.2.0/path", "main", "v0.2"} {
		r.Tag = tag
		if _, err := r.candidate("v0.1.0"); err == nil {
			t.Fatal(tag)
		}
	}
	r.Tag = "v0.2.0"
	r.Prerelease = true
	if _, err := r.candidate("v0.1.0"); err == nil {
		t.Fatal("prerelease accepted")
	}
}

func TestUpdateVerificationAndRecovery(t *testing.T) {
	dir := t.TempDir()
	next := update{tag: "v0.1.10", size: 3, digest: fmt.Sprintf("%x", sha256.Sum256([]byte("exe")))}
	for _, bad := range []string{"ex", "bad", "extra"} {
		if _, err := next.stage(dir, strings.NewReader(bad)); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	if files, _ := os.ReadDir(dir); len(files) > 0 {
		t.Fatal("failed download left files")
	}
	exe := filepath.Join(dir, "skill stats.exe")
	if err := os.WriteFile(exe, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	file, err := next.stage(dir, strings.NewReader("exe"))
	if err != nil {
		t.Fatal(err)
	}
	if err := replaceAndStart(exe, file); err == nil {
		t.Fatal("invalid executable started")
	}
	if b, err := os.ReadFile(exe); err != nil || string(b) != "old" {
		t.Fatal("did not roll back", err)
	}
	if err := new(Updater).Install("v1.2.3"); err == nil {
		t.Fatal("unchecked version accepted")
	}
}
