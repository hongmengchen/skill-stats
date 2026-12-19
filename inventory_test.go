package main

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func isolatedInventory(t *testing.T) string {
	t.Helper()
	home := expandBase(t.TempDir())
	for _, key := range []string{"HOME", "USERPROFILE"} {
		t.Setenv(key, home)
	}
	for _, key := range []string{"CODEX_HOME", "CLAUDE_CONFIG_DIR", "GEMINI_CLI_HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "HMCK_V2_ROOT"} {
		t.Setenv(key, "")
	}
	return home
}

func fixtureFile(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return p
}
func inventoryItem(t *testing.T, r InventoryReport, name string) Installation {
	t.Helper()
	for _, it := range r.Items {
		if it.Name == name {
			return it
		}
	}
	t.Fatalf("missing %q: %+v", name, r)
	return Installation{}
}
func hasIssue(i Installation, code string) bool {
	return slices.ContainsFunc(i.Issues, func(p Issue) bool { return p.Code == code })
}

func linkDir(t *testing.T, target, link string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		// Exercise Windows junctions without requiring Developer Mode.
		cmd := exec.Command("pwsh.exe", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", "New-Item -ItemType Junction -Path $env:DEMO_LINK -Target $env:DEMO_TARGET -ErrorAction Stop")
		cmd.Env = append(os.Environ(), "DEMO_LINK="+link, "DEMO_TARGET="+target)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("junction: %v %s", err, out)
		}
	} else if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}
func treeState(t *testing.T, dir string) map[string]string {
	t.Helper()
	state := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		switch {
		case entry.Type().IsRegular():
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			state[path] = fmt.Sprintf("%x", sha256.Sum256(b))
		case entry.Type()&os.ModeSymlink != 0 || isJunction(path, entry.Type()):
			state[path], err = os.Readlink(path)
		default:
			state[path] = entry.Type().String()
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func TestInventoryJunctionsAndHistory(t *testing.T) {
	home := isolatedInventory(t)
	store := filepath.Join(home, ".config", "magpie")
	dir := filepath.Join(store, "library/skills/demo-use")
	fixtureFile(t, dir, "SKILL.md", "hello")
	fixtureFile(t, store, "library.json", `{"skills":[{"name":"demo-use","source":{"kind":"git","repo":"git@git.example.invalid:demo/modules.git","path":"skills/demo-use"}}]}`)
	for _, agent := range []string{".codex", ".claude"} {
		linkDir(t, dir, filepath.Join(home, agent, "skills/demo-use"))
	}
	var tr Tracker
	r := tr.Inventory("")
	if r.Copies != 1 || r.Entrances != 2 || r.Skills != 1 || len(r.Items[0].Issues) != 0 || r.Historical != 0 {
		t.Fatalf("%+v", r)
	}
	if tr.InventoryPreview(r.Items[0].ID).Content != "hello" || tr.InventoryPreview(dir).Content != "" {
		t.Fatal("preview is not restricted to IDs")
	}
	file := fixtureFile(t, home, ".agents/skills/demo-use/SKILL.md", "hello")
	fixtureFile(t, home, ".agents/.skill-lock.json", `{"version":3,"skills":{"demo-use":{"sourceType":"git","sourceUrl":"https://git.example.invalid/demo/modules","skillPath":"skills/demo-use/SKILL.md"}}}`)
	now := time.Now()
	tr.records = []Usage{{Agent: codex, Skill: "demo-use", file: file, At: now}, {Agent: codex, Skill: "demo-use", At: now}, {Agent: codex, Skill: "demo-retired", At: now}}
	before := treeState(t, home)
	r = tr.Inventory("")
	if r.Skills != 1 || r.Copies != 2 || r.Entrances != 3 || r.Historical != 2 {
		t.Fatalf("%+v", r)
	}
	for _, it := range r.Items {
		if !it.Ambiguous || !hasIssue(it, "duplicate") || (it.Count == 1) != (it.Directory == filepath.Dir(file)) {
			t.Fatalf("bad history: %+v", it)
		}
	}
	diff := tr.InventoryDiff(r.Items[0].ID, r.Items[1].ID)
	if len(diff.Changed)+len(diff.Issues) != 0 || !maps.Equal(before, treeState(t, home)) {
		t.Fatal("changed managed files")
	}
	fixtureFile(t, dir, "references/demo.md", "new")
	if diff := tr.InventoryDiff(r.Items[0].ID, r.Items[1].ID); len(diff.Added)+len(diff.Missing) != 1 {
		t.Fatal(diff)
	}
}

func TestSuiteTransitions(t *testing.T) {
	home := isolatedInventory(t)
	store := filepath.Join(home, ".config/magpie")
	root := filepath.Join(store, "library/skills")
	const md = "[task](../demo-task/SKILL.md#demo)\n[external](https://git.example.invalid/SKILL.md)\n~~~\n[bad](../demo-fake/SKILL.md)\n~~~\n`[inline](../not-real/SKILL.md)`"
	fixtureFile(t, root, "demo-use-team/SKILL.md", md)
	fixtureFile(t, root, "demo-task-team/SKILL.md", "new")
	old := fixtureFile(t, root, "demo-task/SKILL.md", "old")
	records := `{"skills":[{"name":"demo-use-team","called":"demo-use","source":{"kind":"git","repo":"git@git.example.invalid:demo/new","path":"skills/demo-use"}},{"name":"demo-task-team","called":"demo-task","source":{"kind":"git","repo":"git@git.example.invalid:demo/new","path":"skills/demo-task"}}`
	fixtureFile(t, store, "library.json", records+`,{"name":"demo-task","source":{"kind":"git","repo":"git@git.example.invalid:demo/old","path":"skills/demo-task"}}]}`)
	var tr Tracker
	it := inventoryItem(t, tr.Inventory(""), "demo-use-team")
	if it.Original != "demo-use" || !hasIssue(it, "reference-cross") || hasIssue(it, "reference-missing") {
		t.Fatal(it)
	}
	fixtureFile(t, store, "library.json", records+"]}")
	if !hasIssue(inventoryItem(t, tr.Inventory(""), it.Name), "reference-unknown") {
		t.Fatal("unknown source")
	}
	if err := os.Remove(old); err != nil {
		t.Fatal(err)
	}
	if !hasIssue(inventoryItem(t, tr.Inventory(""), it.Name), "reference-missing") {
		t.Fatal("missing member")
	}
	for _, name := range []string{"demo-use", "demo-task"} {
		path := filepath.Join(root, name, "SKILL.md")
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(filepath.Join(root, name+"-team", "SKILL.md"), path); err != nil {
			t.Fatal(err)
		}
	}
	fixtureFile(t, store, "library.json", strings.ReplaceAll(records, "-team", "")+"]}")
	if it := inventoryItem(t, tr.Inventory(""), "demo-use"); len(it.Issues) != 0 {
		t.Fatal(it)
	}
}
