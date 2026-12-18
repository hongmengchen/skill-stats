package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func writeDigestFixture(t *testing.T, root, name, content string) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestCompareFoldersRelativeToLeft(t *testing.T) {
	left, right := t.TempDir(), t.TempDir()
	for _, root := range []string{left, right} {
		writeDigestFixture(t, root, "SKILL.md", "demo-use")
		writeDigestFixture(t, root, "references/中文.md", "a\r\n")
	}
	writeDigestFixture(t, right, "references/中文.md", "a\n")
	writeDigestFixture(t, right, "scripts/z", "")
	writeDigestFixture(t, right, "a", "demo")
	writeDigestFixture(t, left, "references/old", "demo")
	writeDigestFixture(t, left, ".git/index", "ignored")
	got := compareFolders(t.Context(), left, right)
	want := FileDiff{Added: []string{"a", "scripts/z"}, Missing: []string{"references/old"}, Changed: []string{"references/中文.md"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("diff = %+v, want %+v", got, want)
	}
}

func TestCheckBaselineManagerVectors(t *testing.T) {
	// Independent Node crypto vectors. "a.txt" precedes "a/样例" only
	// in CLI path order. CRLF in a binary file must survive both hashes.
	for _, tc := range []struct {
		algorithm, hash string
		excluded        []string
	}{
		{"skills-computed-sha256", "4517993782fa22897c502a714f89be0d70488e5b837f391c6b80f4891f8018d1",
			[]string{"a/metadata.json", "__pycache__/x", "a/__pypackages__/y"}},
		{"magpie-sha256", "09b3499667377f608917f7f4fe634b63a9a4da9e809475291a349dd61dd0b172",
			[]string{".magpie-library", "a/.ds_Store", "Desktop.INI", "a/Thumbs.DB"}},
	} {
		t.Run(tc.algorithm, func(t *testing.T) {
			root := t.TempDir()
			writeDigestFixture(t, root, "SKILL.md", "---\r\nname: demo-use\r\n---\r\n")
			writeDigestFixture(t, root, "a/样例", "配套\r\n")
			writeDigestFixture(t, root, "a.txt", "txt")
			writeDigestFixture(t, root, "references/demo.bin", "\x00\r\n")
			writeDigestFixture(t, root, ".git/index", "ignored")
			for _, name := range tc.excluded {
				writeDigestFixture(t, root, name, "ignored")
			}
			source := Evidence{Algorithm: tc.algorithm, Hash: tc.hash}
			item := Installation{Directory: root, Present: true, Name: "demo-use", Original: "demo-use", Sources: []Evidence{source, source}}
			if status, issues := checkBaseline(t.Context(), item); status != "与安装基线一致" || len(issues) != 0 {
				t.Fatalf("matched hash: %s %+v", status, issues)
			}
			item.Original = "demo-task"
			if status, issues := checkBaseline(t.Context(), item); status != "与安装基线一致" || len(issues) != 0 {
				t.Fatalf("post-rename hash: %s %+v", status, issues)
			}
			item.Original = item.Name
			writeDigestFixture(t, root, "references/demo.bin", "\x00\n")
			if status, issues := checkBaseline(t.Context(), item); status != "与安装基线不同" || len(issues) != 1 {
				t.Fatalf("references-only edit: %s %+v", status, issues)
			}
			writeDigestFixture(t, root, "references/demo.bin", "\x00\r\n")
			item.Name = "demo-use-team"
			alias := "---\r\nname: demo-use-team\r\n---\r\n"
			writeDigestFixture(t, root, "SKILL.md", alias)
			if status, issues := checkBaseline(t.Context(), item); status != "未核验" || len(issues) != 1 || issues[0].Code != "baseline-alias" {
				t.Fatalf("alias: %s %+v", status, issues)
			}
			if b, err := os.ReadFile(filepath.Join(root, "SKILL.md")); err != nil || string(b) != alias {
				t.Fatal("alias was modified")
			}
		})
	}
}

func TestCheckBaselineUnverified(t *testing.T) {
	// The nonexistent directory also catches unwanted reads.
	item := Installation{Directory: filepath.Join(t.TempDir(), "demo-absent")}
	for _, algorithm := range []string{"", "unknown", "skills-file-sha256", "skills-legacy-sha256", "magpie-sync", "skills-folder", "sha256", "magpie-sha256"} {
		hash := strings.Repeat("0", 64)
		if algorithm == "magpie-sha256" {
			hash = strings.Repeat("x", 64)
		}
		item.Sources = []Evidence{{Algorithm: algorithm, Hash: hash}}
		if status, issues := checkBaseline(t.Context(), item); status != "未核验" || len(issues) != 0 {
			t.Fatalf("%s: %s %+v", algorithm, status, issues)
		}
	}
	item.Sources = []Evidence{{Algorithm: magpieSHA, Hash: strings.Repeat("a", 64)}, {Algorithm: magpieSHA, Hash: strings.Repeat("b", 64)}}
	if status, issues := checkBaseline(t.Context(), item); status != "未核验" || len(issues) != 1 || issues[0].Code != "baseline-conflict" {
		t.Fatalf("conflicting sources: %s %+v", status, issues)
	}
	item.Sources = item.Sources[:1]
	for _, code := range []string{"pending", "missing"} {
		item.Issues = []Issue{{Code: code}}
		if status, issues := checkBaseline(t.Context(), item); status != "未核验" || len(issues) != 0 {
			t.Fatalf("%s: %s %+v", code, status, issues)
		}
	}
}

func TestCompareFoldersFailsClosed(t *testing.T) {
	left, right := t.TempDir(), t.TempDir()
	writeDigestFixture(t, left, "SKILL.md", "demo-use")
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if got := compareFolders(cancelled, left, right); !reflect.DeepEqual(got, FileDiff{Issues: []Issue{digestCancelled}}) {
		t.Fatalf("cancelled: %+v", got)
	}
	if got := compareFolders(t.Context(), left, filepath.Join(right, "demo-private")); !reflect.DeepEqual(got, FileDiff{Issues: []Issue{digestReadError}}) {
		t.Fatalf("missing directory: %+v", got)
	}
	writeDigestFixture(t, right, "one", "1")
	if err := os.Truncate(filepath.Join(right, "one"), digestMaxBytes); err != nil {
		t.Fatal(err)
	}
	writeDigestFixture(t, right, "two", "2")
	if got := compareFolders(t.Context(), left, right); !reflect.DeepEqual(got, FileDiff{Issues: []Issue{digestLimit}}) {
		t.Fatalf("cumulative size limit: %+v", got)
	}
	deep := t.TempDir()
	writeDigestFixture(t, deep, strings.Repeat("d/", digestMaxDepth+1)+"file", "demo")
	if got := compareFolders(t.Context(), left, deep); !reflect.DeepEqual(got, FileDiff{Issues: []Issue{digestLimit}}) {
		t.Fatalf("depth limit: %+v", got)
	}
}

func TestCompareFoldersEntryLimit(t *testing.T) {
	left, right := t.TempDir(), t.TempDir()
	for i := 0; i < digestMaxEntries; i++ {
		writeDigestFixture(t, right, "references/"+strconv.Itoa(i), "")
	}
	// The folder itself also counts, so the combined total exceeds the cap.
	if got := compareFolders(t.Context(), left, right); !reflect.DeepEqual(got, FileDiff{Issues: []Issue{digestLimit}}) {
		t.Fatalf("entry limit: %+v", got)
	}
}

func TestCompareFoldersNoLinks(t *testing.T) {
	for _, kind := range []string{"outside", "cycle", "broken", "junction"} {
		t.Run(kind, func(t *testing.T) {
			left, base := t.TempDir(), t.TempDir()
			right, target := filepath.Join(base, "right"), filepath.Join(base, "target")
			if err := os.Mkdir(right, 0700); err != nil {
				t.Fatal(err)
			}
			writeDigestFixture(t, target, "demo-private", "demo")
			link := filepath.Join(right, "linked")
			switch kind {
			case "cycle":
				target = right
			case "broken":
				target = filepath.Join(target, "demo-absent")
			}
			if kind == "junction" {
				if runtime.GOOS != "windows" {
					t.Skip("Windows junction")
				}
				cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", "linked", `..\target`)
				cmd.Dir = right
				if err := cmd.Run(); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Symlink(target, link); err != nil {
				t.Skipf("symlink unavailable: %v", err)
			}
			if got := compareFolders(t.Context(), left, right); !reflect.DeepEqual(got, FileDiff{Issues: []Issue{digestLink}}) {
				t.Fatalf("link: %+v", got)
			}
			item := Installation{Directory: right, Sources: []Evidence{{Algorithm: skillsComputedSHA, Hash: strings.Repeat("a", 64)}}}
			if status, issues := checkBaseline(t.Context(), item); status != "未核验" || !reflect.DeepEqual(issues, []Issue{digestLink}) {
				t.Fatalf("link baseline: %s %+v", status, issues)
			}
		})
	}
}
