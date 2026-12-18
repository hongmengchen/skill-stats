package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInventoryScope(t *testing.T) {
	home := isolatedInventory(t)
	var projects []string
	for i := range 3 {
		project := filepath.Join(home, fmt.Sprintf("demo-project-%d", i))
		projects = append(projects, project)
		fixtureFile(t, project, ".agents/skills/demo-code/SKILL.md", "demo")
		lock := fmt.Sprintf(`{"version":2,"skills":{"demo-code":{"source":"demo-org/demo-kit","skillPath":"demo/demo-code","ref":"v%d"}}}`, i)
		if i == 2 {
			lock = "{"
		}
		fixtureFile(t, project, "skills-lock.json", lock)
	}
	var tr Tracker
	if err := tr.SaveSettings(Preferences{Projects: strings.Join(projects, "\n")}); err != nil {
		t.Fatal(err)
	}
	r := tr.Inventory("")
	if r.Copies != 3 || r.Skills != 2 || len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != "source-invalid" {
		t.Fatalf("%+v", r)
	}
	for _, i := range r.Items {
		if hasIssue(i, "duplicate") || hasIssue(i, "multiple-sources") {
			t.Fatalf("disjoint version pins: %+v", i)
		}
	}
	fixtureFile(t, home, ".agents/skills/demo-code/SKILL.md", "demo")
	fixtureFile(t, home, ".agents/.skill-lock.json", `{"version":3,"skills":{"demo-code":{"source":"demo-org/demo-kit","skillPath":"other/demo-code"}}}`)
	r = tr.Inventory(projects[0])
	if r.Copies != 2 || r.Skills != 2 || len(r.Diagnostics) != 0 {
		t.Fatal(r)
	}
	for _, i := range r.Items {
		if !hasIssue(i, "multiple-sources") {
			t.Fatal(i)
		}
	}
}

func TestInventorySelectedSourceAlongsideDependencies(t *testing.T) {
	home := isolatedInventory(t)
	repo := filepath.Join(home, "demo-source")
	fixtureFile(t, repo, ".git/config", "[remote \"origin\"]\n url = git@git.example.invalid:demo/source.git\n")
	fixtureFile(t, repo, ".agents/skills/demo-own/SKILL.md", "maintained here")
	fixtureFile(t, repo, ".agents/skills/demo-dep/SKILL.md", "installed here")
	fixtureFile(t, repo, "skills-lock.json", `{"version":2,"skills":{"demo-dep":{"source":"demo/vendor","skillPath":"skills/demo-dep"}}}`)
	shared := filepath.Join(home, ".config/magpie/library/skills/demo-link")
	fixtureFile(t, shared, "SKILL.md", "shared")
	linkDir(t, shared, filepath.Join(repo, ".agents/skills/demo-link"))
	for _, project := range []string{"", repo} {
		s := newScanner(t.Context())
		s.scan(Preferences{Projects: project, Repositories: repo}, nil)
		own := inventoryItem(t, s.InventoryReport, "demo-own")
		dep := inventoryItem(t, s.InventoryReport, "demo-dep")
		link := inventoryItem(t, s.InventoryReport, "demo-link")
		if s.Copies != 3 || s.Entrances != 3 || own.Maintenance != own.Directory ||
			sourceKey(&own) != "git.example.invalid/demo/source//.agents/skills/demo-own" ||
			dep.Maintenance != "" || dep.Manager != "Skills CLI" || link.Maintenance != "" {
			t.Fatal(s.InventoryReport)
		}
	}
}

func TestInventoryLimitsAndJunctionFailures(t *testing.T) {
	home := isolatedInventory(t)
	root := filepath.Join(home, ".codex/skills")
	outside := filepath.Join(home, "demo-unselected")
	fixtureFile(t, outside, "SKILL.md", "forbidden")
	linkDir(t, outside, filepath.Join(root, "demo-outside"))
	loop := filepath.Join(root, "demo-loop")
	sub := filepath.Join(root, "demo-broken")
	// Create targets before linking (required by some versions of PowerShell).
	for _, path := range []string{loop, sub} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		linkDir(t, path, path+"-link")
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Rename(loop+"-link", loop); err != nil {
		t.Fatal(err)
	}
	var tr Tracker
	r := tr.Inventory("")
	if r.Copies != 0 || r.Entrances != 3 {
		t.Fatalf("%+v", r)
	}
	for name, code := range map[string]string{"demo-outside": "outside", "demo-loop": "loop", "demo-broken-link": "broken"} {
		it := inventoryItem(t, r, name)
		if !hasIssue(it, code) || tr.InventoryPreview(it.ID).Content != "" {
			t.Fatal(it)
		}
	}
	s := newScanner(t.Context())
	s.budget = 1
	s.scan(Preferences{}, nil)
	if len(s.Diagnostics) == 0 || s.Diagnostics[0].Code != "limit" {
		t.Fatal(s.Diagnostics)
	}
}

func TestInventoryRepositoryAndPlugins(t *testing.T) {
	home := isolatedInventory(t)
	repo := filepath.Join(home, "demo-source")
	fixtureFile(t, repo, ".git/config", "[remote \"origin\"]\n url = https://demo:demo-secret@git.example.invalid/demo/demo-kit.git\n")
	fixtureFile(t, repo, "skills/demo-ref/SKILL.md", "repo")
	fixtureFile(t, home, ".codex/plugins/cache/demo/demo-suite/1/skills/demo-cmd/SKILL.md", "plugin")
	fixtureFile(t, home, ".gemini/antigravity/skills/demo-legacy/SKILL.md", "antigravity")
	fixtureFile(t, home, ".config/magpie/library.json", `{"skills":[{"name":"demo-pending","pending":true,"missing":["references/demo.md"]}]}`)
	var tr Tracker
	if err := tr.SaveSettings(Preferences{Repositories: repo}); err != nil {
		t.Fatal(err)
	}
	r := tr.Inventory("")
	if r.Copies != 3 || r.Entrances != 2 {
		t.Fatalf("%+v", r)
	}
	ref := inventoryItem(t, r, "demo-ref")
	if ref.Maintenance == "" || !strings.Contains(ref.Distribution, "git.example.invalid") || strings.Contains(ref.SafeSource, "example") || strings.Contains(ref.Distribution, "demo-secret") {
		t.Fatal(ref)
	}
	item := inventoryItem(t, r, "demo-pending")
	if item.Present || !hasIssue(item, "pending") || !hasIssue(item, "missing") {
		t.Fatal(item)
	}
	fixtureFile(t, home, ".agents/skills/demo-ref/SKILL.md", "[manual](../demo-manual/SKILL.md)")
	fixtureFile(t, home, ".agents/skills/demo-manual/SKILL.md", "another kit")
	fixtureFile(t, home, ".agents/.skill-lock.json", `{"version":3,"skills":{
	"demo-ref":{"sourceUrl":"git@git.example.invalid:demo/demo-kit","skillPath":"skills/demo-ref/SKILL.md"},
	"demo-manual":{"sourceUrl":"git@git.example.invalid:demo/demo-kit","skillPath":"unrelated/demo-manual/SKILL.md"}}}`)
	r = tr.Inventory("")
	for _, it := range r.Items {
		if it.Name == "demo-ref" && it.Manager == "Skills CLI" {
			if !hasIssue(it, "reference-cross") || !strings.Contains(it.Maintenance, ref.Maintenance) {
				t.Fatal(it)
			}
			return
		}
	}
	t.Fatal("missing global copy")
}
