package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type archiveEntry struct {
	name, content string
	kind          byte
}

func ownedArchive(t *testing.T, entries ...archiveEntry) []byte {
	t.Helper()
	var buffer bytes.Buffer
	gz := gzip.NewWriter(&buffer)
	w := tar.NewWriter(gz)
	for _, entry := range entries {
		header := &tar.Header{Name: entry.name, Mode: 0644, Size: int64(len(entry.content)), Typeflag: entry.kind}
		if entry.kind == tar.TypeXGlobalHeader {
			header = &tar.Header{Typeflag: tar.TypeXGlobalHeader, PAXRecords: map[string]string{"comment": "snapshot"}}
		}
		if entry.kind == tar.TypeSymlink {
			header.Size = 0
			header.Linkname = "elsewhere"
		}
		if err := w.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if header.Size > 0 {
			if _, err := w.Write([]byte(entry.content)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestParseOwnedRepository(t *testing.T) {
	valid := map[string]string{
		" alice/demo ": "alice/demo", "https://github.com/alice/demo/": "alice/demo",
		"https://GitHub.com/alice/demo.git": "alice/demo", "alice/my.skills": "alice/my.skills",
	}
	for input, want := range valid {
		if got, err := parseOwnedRepository(input); err != nil || got != want {
			t.Errorf("%q: got %q, %v", input, got, err)
		}
	}
	for _, input := range []string{"", "demo", "../demo", "alice/../demo", "alice/demo..git", "http://github.com/alice/demo", "https://evil.invalid/alice/demo", "https://user:secret@github.com/alice/demo", "https://github.com:443/alice/demo", "https://github.com/alice/demo?token=secret", "https://github.com/alice/demo?", "https://github.com/alice/demo#x", "alice/demo/extra", `alice\demo`} {
		if got, err := parseOwnedRepository(input); err == nil {
			t.Errorf("accepted %q as %q", input, got)
		}
	}
}

func TestOwnedArchiveSnapshot(t *testing.T) {
	root := "demo-" + strings.Repeat("a", 40)
	data := ownedArchive(t,
		archiveEntry{"pax_global_header", "", tar.TypeXGlobalHeader},
		archiveEntry{root + "/skills/beta/SKILL.md", "---\nname: beta\ndescription: >\n  First line\n  second line\n---\n# Beta\n", 0},
		archiveEntry{root + "/skills/alpha/SKILL.md", "---\nname: alpha\ndescription: 'A: description'\n---\n# Alpha\n", 0},
		archiveEntry{root + "/broken/SKILL.md", "---\nname: [bad\n---\n# Kept\n", 0},
		archiveEntry{root + "/other/image.png", "binary", 0},
		archiveEntry{root + "/linked", "", tar.TypeSymlink},
	)
	snapshot, err := readOwnedArchive(data, "alice/demo")
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Revision != strings.Repeat("a", 40) || snapshot.Repository != "alice/demo" || len(snapshot.Skills) != 3 || snapshot.SkippedLinks != 1 {
		t.Fatalf("unexpected snapshot: %+v", snapshot)
	}
	if s := snapshot.Skills[0]; s.Name != "alpha" || s.Description != "A: description" || !strings.Contains(s.Rendered, "<h1>Alpha</h1>") {
		t.Fatalf("unexpected alpha: %+v", s)
	}
	if s := snapshot.Skills[1]; s.Name != "beta" || s.Description != "First line second line" || !strings.Contains(s.Content, "# Beta") {
		t.Fatalf("unexpected beta: %+v", s)
	}
	if s := snapshot.Skills[2]; s.Name != "broken" || !s.MetadataWarning {
		t.Fatalf("malformed metadata was not reported: %+v", s)
	}
}

func TestOwnedArchiveRejectsIncompleteAndUnsafeContent(t *testing.T) {
	good := ownedArchive(t, archiveEntry{"demo-123/skills/a/SKILL.md", "# a", 0})
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"truncated gzip", good[:len(good)-8]},
		{"non archive", []byte("not gzip")},
		{"parent traversal", ownedArchive(t, archiveEntry{"demo/../../SKILL.md", "x", 0})},
		{"windows path", ownedArchive(t, archiveEntry{`demo\SKILL.md`, "x", 0})},
		{"multiple roots", ownedArchive(t, archiveEntry{"demo/a/SKILL.md", "x", 0}, archiveEntry{"other/b/SKILL.md", "y", 0})},
		{"duplicate", ownedArchive(t, archiveEntry{"demo/a/SKILL.md", "x", 0}, archiveEntry{"demo/a/skill.md", "y", 0})},
		{"oversize", ownedArchive(t, archiveEntry{"demo/a/SKILL.md", strings.Repeat("x", ownedFileLimit+1), 0})},
		{"git lfs pointer", ownedArchive(t, archiveEntry{"demo/a/SKILL.md", "version https://git-lfs.github.com/spec/v1\noid sha256:abc\nsize 42\n", 0})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := readOwnedArchive(tc.data, "alice/demo"); err == nil {
				t.Fatal("accepted invalid snapshot")
			}
		})
	}
}

func TestOwnedArchiveHTTPAndRedirects(t *testing.T) {
	data := ownedArchive(t, archiveEntry{"demo-revision/SKILL.md", "# remote", 0})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			w.Write(data)
		case "/private":
			http.NotFound(w, r)
		case "/busy":
			w.WriteHeader(http.StatusTooManyRequests)
		case "/truncated":
			w.Write(data[:len(data)-8])
		}
	}))
	defer server.Close()
	snapshot, err := fetchOwnedArchive(server.Client(), server.URL+"/ok", "alice/demo")
	if err != nil || len(snapshot.Skills) != 1 || snapshot.Skills[0].Name != "demo" || snapshot.FetchedAt.IsZero() {
		t.Fatalf("snapshot %+v: %v", snapshot, err)
	}
	for _, suffix := range []string{"/private", "/busy", "/truncated"} {
		if _, err := fetchOwnedArchive(server.Client(), server.URL+suffix, "alice/demo"); err == nil {
			t.Fatalf("accepted %s", suffix)
		}
	}
	for _, raw := range []string{"http://github.com/a", "https://github.com:443/a", "https://github.com.evil.invalid/a", "https://127.0.0.1/a", "https://u:p@github.com/a"} {
		u, _ := url.Parse(raw)
		if err := githubRedirect(&http.Request{URL: u}, []*http.Request{{}}); err == nil {
			t.Errorf("accepted redirect %s", raw)
		}
	}
	for _, raw := range []string{"https://github.com/a", "https://codeload.github.com/a"} {
		u, _ := url.Parse(raw)
		if err := githubRedirect(&http.Request{URL: u}, []*http.Request{{}}); err != nil {
			t.Errorf("rejected %s: %v", raw, err)
		}
	}
}

func TestOwnedBindingIndependentFromSettings(t *testing.T) {
	t.Setenv("HMCK_V2_ROOT", "")
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	tracker := newTracker()
	if got, err := tracker.OwnedBinding(); err != nil || got != "" {
		t.Fatalf("initial binding %q: %v", got, err)
	}
	settings, _ := settingsFile()
	owned, _ := ownedBindingFile()
	if err := store(owned, ownedBinding{Repository: "alice/demo"}, false); err != nil {
		t.Fatal(err)
	}
	if err := tracker.SaveSettings(Preferences{Theme: "dark"}); err != nil {
		t.Fatal(err)
	}
	if got, err := tracker.OwnedBinding(); err != nil || got != "alice/demo" {
		t.Fatalf("binding %q: %v", got, err)
	}
	if _, err := os.Stat(settings); err != nil {
		t.Fatal(err)
	}
	if _, err := tracker.BindOwnedRepository("https://not-github.invalid/secret"); err == nil {
		t.Fatal("invalid binding accepted")
	}
	if got, _ := tracker.OwnedBinding(); got != "alice/demo" {
		t.Fatal("failed bind replaced previous binding")
	}
	if err := os.WriteFile(owned, []byte("bad config"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := tracker.OwnedBinding(); err == nil {
		t.Fatal("corrupt binding silently accepted")
	}
	if got, _ := os.ReadFile(owned); string(got) != "bad config" {
		t.Fatal("corrupt binding overwritten")
	}
	if filepath.Dir(settings) != filepath.Dir(owned) {
		t.Fatal("unexpected binding location")
	}
}

// Optional verification against a separately downloaded public GitHub archive.
func TestOwnedPublicArchiveFixture(t *testing.T) {
	fixture := os.Getenv("SKILL_STATS_ARCHIVE_FIXTURE")
	if fixture == "" {
		t.Skip("set SKILL_STATS_ARCHIVE_FIXTURE to a public archive")
	}
	data, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := readOwnedArchive(data, "hongmengchen/skills")
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Skills) == 0 || snapshot.Revision == "" {
		t.Fatal("public archive has no recognized skills or revision")
	}
	fmt.Printf("Public archive: %d skills, commit %.12s\n", len(snapshot.Skills), snapshot.Revision)
}
