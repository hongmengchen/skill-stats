package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSourceRepositoryIdentity(t *testing.T) {
	const repo = "git.example.invalid/demo-org/demo-Sub/demo-kit"
	for raw, want := range map[string]string{
		"git@Git.Example.Invalid:demo-org/demo-Sub/demo-kit.git":                                                             repo,
		"ssh://demo-user@git.example.invalid:22/demo-org/demo-Sub/demo-kit.git/":                                             repo,
		"https://demo-user:demo-secret@GIT.example.invalid:443/demo-org/demo-Sub/demo-kit.git?token=demo-secret#demo-secret": repo,
		"http://git.example.invalid:80/demo-org/demo-Sub/demo-kit":                                                           repo,
		repo: repo,
		"ssh://git@git.example.invalid:2222/demo-org/demo-kit.git": "git.example.invalid:2222/demo-org/demo-kit",
		"https://git.example.invalid:8443/demo-org/demo-kit":       "git.example.invalid:8443/demo-org/demo-kit",
		"git.example.invalid:8443/demo-org/demo-kit":               "git.example.invalid:8443/demo-org/demo-kit",
		"demo-org/demo-kit": "github.com/demo-org/demo-kit",
		"https://demo-other.example.invalid/demo-org/demo-kit":         "demo-other.example.invalid/demo-org/demo-kit",
		"C:/demo-user/demo-kit":                                        "",
		"../demo-kit":                                                  "",
		"/demo-kit":                                                    "",
		"file:///demo-user/demo-kit":                                   "",
		"javascript://demo-host/demo-kit":                              "",
		"https://git.example.invalid/demo-org/%2e%2e/demo-kit":         "",
		"https://demo-secret@git.example.invalid:99999/demo-kit":       "",
		"https://git.example.invalid/demo-org/demo-secret%40demo-host": "",
		"git@demo-host:demo-org/../../demo-kit":                        "",
	} {
		if got := normalizeRepo(raw); got != want {
			t.Errorf("normalizeRepo(%q) = %q, want %q", raw, got, want)
		}
	}
}

func sourceFixture(t *testing.T, kind, body string) ([]installRecord, []Issue) {
	t.Helper()
	root := t.TempDir()
	name := map[string]string{"magpie": "library.json", "global": ".skill-lock.json", "project": "skills-lock.json"}[kind]
	file := filepath.Join(root, name)
	if err := os.WriteFile(file, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	records, issues := readRecords(root, name, kind)
	data, err := os.ReadFile(file)
	if err != nil || string(data) != body {
		t.Fatal("source file was changed")
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 1 {
		t.Fatal("unexpected files in source directory")
	}
	result, err := json.Marshal([]any{records, issues})
	if err != nil || strings.Contains(string(result), "demo-secret") || strings.Contains(string(result), "://") {
		t.Fatal("unsafe source or diagnostic")
	}
	return records, issues
}

func TestSourceProjectLock(t *testing.T) {
	sum := strings.Repeat("a1", 32)
	records, issues := sourceFixture(t, "project", "\ufeff"+`{"version":2,"skills":{
		"demo-team":{"skillName":"demo","source":"demo-org/demo-kit","sourceType":"git","sourceUrl":"git@git.example.invalid:demo-org/demo-kit.git",
		"skillPath":"skills\\demo\\SKILL.md","ref":"demo-main","commit":"eacdf012","computedHash":"`+sum+`",
		"agents":["demo-a","demo-b"],"installedAgents":["demo-b","demo-c","Demo Code","https://demo-secret"]},
		"demo-team":{"source":"https://git.example.invalid/demo-org/demo-kit","skillPath":"other/demo/SKILL.md"},
		"demo-file":{"skillPath":"SKILL.md","computedHash":"`+sum+`","computedHashScope":"skill-file"},
		"demo-local":{"sourceType":"local","source":"../demo-local","skillPath":"/demo-secret"},
		"demo-unknown":{"sourceType":"git","source":"demo-org/demo-kit","computedHash":"abcd"},
		"demo-other":{"source":"demo-org/demo-kit","sourceType":"gitlab"}
	}}`)
	if len(records) != 6 || len(issues) != 0 {
		t.Fatalf("records %d issues %v", len(records), issues)
	}
	first := records[0]
	if first.Name != "demo-team" || first.Original != "demo" || !slices.Equal(first.Agents, []string{"demo-a", "demo-b", "demo-c", "Demo Code"}) {
		t.Fatalf("name or agents: %+v", first)
	}
	want := Evidence{Manager: "Skills CLI", Origin: "skills-lock.json", Kind: "git", Repo: "git.example.invalid/demo-org/demo-kit", Path: "skills/demo", Ref: "demo-main", Commit: "eacdf012", Hash: sum, Algorithm: "skills-computed-sha256"}
	if first.Evidence != want || records[1].Evidence.Repo != want.Repo || records[1].Evidence.Path != "other/demo" {
		t.Fatalf("conflicting records: %+v", records[:2])
	}
	if e := records[2].Evidence; e.Algorithm != "skills-file-sha256" || e.Path != "." {
		t.Fatalf("root file: %+v", e)
	}
	if e := records[3].Evidence; e.Dir != "../demo-local" || e.Repo != "" || e.Path != "" {
		t.Fatalf("local: %+v", e)
	}
	if e := records[4].Evidence; e.Repo != "" || e.Algorithm == "skills-computed-sha256" {
		t.Fatalf("unverified: %+v", e)
	}
	if records[5].Evidence.Repo != "gitlab.com/demo-org/demo-kit" {
		t.Fatal("lost GitLab source")
	}
}

func TestSourceOlderLocksAndGlobal(t *testing.T) {
	sum := strings.Repeat("a", 64)
	for _, version := range []string{`"version":1,`, "", `"version":99,`} {
		r, issues := sourceFixture(t, "project", "{"+version+`"skills":{"demo-use":{"source":"demo-org/demo-kit","computedHash":"`+sum+`"}}}`)
		if len(issues) != 0 || len(r) != 1 || r[0].Evidence.Hash != sum || r[0].Evidence.Algorithm == "skills-computed-sha256" || r[0].Evidence.Repo != "github.com/demo-org/demo-kit" {
			t.Fatalf("version %q: %+v %v", version, r, issues)
		}
	}
	r, issues := sourceFixture(t, "global", `{"version":3,"lastSelectedAgents":["demo-secret"],"skills":{
		"demo-use":{"sourceUrl":"https://demo-user:demo-secret@git.example.invalid/demo-org/demo-kit.git?token=demo-secret","skillFolderHash":"`+sum+`","installedAgents":["demo-a"]},
		"demo-use-team":{"sourceType":"github","source":"demo-org/demo-kit","contentHash":"aabbccdd"}
	}}`)
	if len(issues) != 0 || len(r) != 2 || !slices.Equal(r[0].Agents, []string{"demo-a"}) || r[1].Original != "" || len(r[1].Agents) != 0 {
		t.Fatalf("global records: %+v %v", r, issues)
	}
	if e := r[0].Evidence; e.Origin != ".skill-lock.json" || e.Repo != "git.example.invalid/demo-org/demo-kit" || e.Algorithm != "skills-folder" || e.Hash != sum || r[1].Evidence.Algorithm != "skills-content" {
		t.Fatalf("global evidence: %+v", r)
	}
}

func TestSourceMagpieRecords(t *testing.T) {
	sum := strings.Repeat("f1", 32)
	r, issues := sourceFixture(t, "magpie", `{"env":{"key":"demo-secret"},"skills":[
		{"name":"demo-use-team","called":"demo-use","agents":["demo-a","demo-b"],
		"source":{"kind":"git","repo":"ssh://git@git.example.invalid:2222/demo-org/demo-kit.git","ref":"demo-main","path":"skills/demo-use"},
		"commit":"123abcdef","hash":"`+sum+`","own":"demo-secret","missing":[]},
		{"name":"demo-task","source":{"kind":"github","repo":"demo-org/demo-kit"},"pending":true,"hash":"`+sum+`"},
		{"name":"demo-x","missing":["demo-secret"],"hash":"`+sum+`"},
		{"name":"demo-folder","source":{"kind":"folder","dir":"C:\\demo-root\\demo-kit","repo":"demo-org/demo-kit"},"from":"https://demo-user:demo-secret@git.example.invalid/demo-org/demo-kit?token=demo-secret"},
		{"name":"demo-hint","from":"demo-org/demo-kit","agents":null,"missing":true},
		{"name":"demo-other","source":{"kind":"folder","dir":"https://demo-secret@git.example.invalid/demo-kit","path":"../demo-secret","ref":"main?key=demo-secret"},"from":"file:///demo-secret"},
		{"name":"demo-gl","source":{"kind":"gitlab","repo":"https://git.example.invalid/demo-org/demo-gl.git"}},
		{"name":"demo-gt","source":{"kind":"gitea","repo":"https://git.example.invalid/demo-org/demo-gt.git"}}
	]}`)
	if len(issues) != 0 || len(r) != 8 {
		t.Fatalf("records %d issues %v", len(r), issues)
	}
	want := Evidence{Manager: "Magpie", Origin: "library.json", Kind: "git", Repo: "git.example.invalid:2222/demo-org/demo-kit", Path: "skills/demo-use", Ref: "demo-main", Commit: "123abcdef", Hash: sum, Algorithm: "magpie-sha256"}
	if r[0].Evidence != want || r[0].Name != "demo-use-team" || r[0].Original != "demo-use" || r[0].Missing || !slices.Equal(r[0].Agents, []string{"demo-a", "demo-b"}) {
		t.Fatalf("alias: %+v", r[0])
	}
	if !r[1].Pending || r[1].Evidence.Repo != "github.com/demo-org/demo-kit" || !r[2].Missing || r[2].Pending || r[1].Evidence.Algorithm == "magpie-sha256" || r[2].Evidence.Algorithm == "magpie-sha256" {
		t.Fatalf("sync state: %+v", r[1:3])
	}
	if e := r[3].Evidence; e.Dir != `C:\demo-root\demo-kit` || e.From != "git.example.invalid/demo-org/demo-kit" || e.Repo != "" {
		t.Fatalf("folder: %+v", e)
	}
	if !r[4].Missing || r[4].Evidence.From != "demo-org/demo-kit" || r[4].Evidence.Repo != "" || r[5].Evidence.Dir != "" {
		t.Fatalf("hint: %+v", r[4:])
	}
	if r[6].Evidence.Repo != "git.example.invalid/demo-org/demo-gl" || r[7].Evidence.Repo != "git.example.invalid/demo-org/demo-gt" {
		t.Fatalf("gitlab/gitea: %+v", r[6:8])
	}
}

func TestSourceInvalidOrMissing(t *testing.T) {
	for _, body := range []string{`{"skills":{"demo-secret":`, `{"skills":[]}`, `{"unknown":"demo-secret"}`, `{"skills":{}}{}`} {
		if r, issues := sourceFixture(t, "project", body); len(r) != 0 || len(issues) != 1 || issues[0].Code != "source-invalid" {
			t.Fatalf("bad document: %+v %v", r, issues)
		}
	}
	if r, issues := sourceFixture(t, "magpie", `{"skills":null}`); len(r)+len(issues) != 0 {
		t.Fatalf("empty library: %+v %v", r, issues)
	}
	r, issues := sourceFixture(t, "project", `{"skills":{"demo-good":{},"../demo-secret":{},"demo-bad":null,"demo-err":{"skillPath":123}}}`)
	if len(r) != 1 || r[0].Name != "demo-good" || len(issues) != 1 || issues[0].Code != "source-entry" {
		t.Fatalf("partial read: %+v %v", r, issues)
	}
	if r, issues := sourceFixture(t, "global", strings.Repeat(" ", maxSourceBytes+1)); len(r) != 0 || len(issues) != 1 || issues[0].Code != "source-limit" {
		t.Fatalf("oversize file: %+v %v", r, issues)
	}
	root := t.TempDir()
	if r, issues := readRecords(root, "skills-lock.json", "project"); len(r)+len(issues) != 0 {
		t.Fatalf("absent file: %+v %v", r, issues)
	}
	if r, issues := readRecords(root, "../demo-secret", "project"); len(r) != 0 || len(issues) != 1 || strings.Contains(issues[0].Message, "demo-secret") {
		t.Fatalf("outside root: %+v %v", r, issues)
	}
}

func TestSourceOutsideLink(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "demo-outside.json")
	if err := os.WriteFile(outside, []byte(`{"skills":{"demo-outside":{}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "skills-lock.json")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if r, issues := readRecords(root, "skills-lock.json", "project"); len(r) != 0 || len(issues) == 0 {
		t.Fatalf("escaped link: %+v %v", r, issues)
	}
}
