package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

type inventoryState struct {
	sync.Mutex
	seq    uint64
	cancel context.CancelFunc
	dirs   map[string]string
}

// One active scan per Tracker. A superseded scan may never replace the ID map.
func (t *Tracker) Inventory(project string) InventoryReport {
	return t.inventoryWithContext(context.Background(), project)
}

func (t *Tracker) inventoryWithContext(parent context.Context, project string) InventoryReport {
	state := &t.inventory
	state.Lock()
	if state.cancel != nil {
		state.cancel()
	}
	ctx, cancel := context.WithTimeout(parent, 45*time.Second)
	defer cancel()
	state.seq++
	seq := state.seq
	state.cancel = cancel
	state.Unlock()
	p, err := t.LoadSettings("", "")
	s := newScanner(ctx)
	if err != nil {
		p = Preferences{}
		s.warn("settings", "扫描设置损坏或不可读，已使用默认目录。")
	}
	if project != "" {
		p.Projects = project
	}
	t.mu.RLock()
	history := t.records
	t.mu.RUnlock()
	s.scan(p, history)
	state.Lock()
	defer state.Unlock()
	if seq == state.seq {
		state.cancel = nil
	}
	if ctx.Err() != nil || seq != state.seq {
		return InventoryReport{Cancelled: true, Diagnostics: []Issue{{"cancelled", "扫描已取消或超时，请缩小范围后刷新。"}}}
	}
	state.dirs = map[string]string{}
	for _, i := range s.Items {
		if i.Present {
			state.dirs[i.ID] = i.Directory
		}
	}
	return s.InventoryReport
}

func (t *Tracker) CancelInventory() bool {
	state := &t.inventory
	state.Lock()
	defer state.Unlock()
	if state.cancel == nil {
		return false
	}
	state.cancel()
	return true
}

func (t *Tracker) inventoryPath(id string) string {
	t.inventory.Lock()
	dir := t.inventory.dirs[id]
	t.inventory.Unlock()
	if dir != "" && plainDir(dir) {
		return dir
	}
	return ""
}

func (t *Tracker) InventoryPreview(id string) SkillPreview {
	dir := t.inventoryPath(id)
	if dir == "" {
		return SkillPreview{}
	}
	return readPreview(dir, "SKILL.md", map[string]bool{})
}

func (t *Tracker) InventoryDiff(left, right string) FileDiff {
	a, b := t.inventoryPath(left), t.inventoryPath(right)
	if a == "" || b == "" {
		return FileDiff{Issues: []Issue{{"unavailable", "实例不可用，请刷新技能库。"}}}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return compareFolders(ctx, a, b)
}

type scanner struct {
	InventoryReport
	ctx       context.Context
	roots     []location
	dirs      map[string]*Installation
	paths     map[string]*Installation
	records   map[string][]installRecord
	checkouts map[*Installation]Evidence
	seenRoots map[string]bool
	budget    int
}

type location struct {
	path, agent, scope, project, repo string
}

func newScanner(ctx context.Context) *scanner {
	return &scanner{ctx: ctx, dirs: map[string]*Installation{}, paths: map[string]*Installation{}, records: map[string][]installRecord{}, checkouts: map[*Installation]Evidence{}, seenRoots: map[string]bool{}, budget: 20000}
}

func (s *scanner) warn(code, msg string) {
	issue := Issue{code, msg}
	if !slices.Contains(s.Diagnostics, issue) {
		s.Diagnostics = append(s.Diagnostics, issue)
	}
}

func (item *Installation) issue(code, msg string) {
	issue := Issue{code, msg}
	if len(item.Issues) < 50 && !slices.Contains(item.Issues, issue) {
		item.Issues = append(item.Issues, issue)
	}
}

func pathKey(p string) string {
	p = filepath.Clean(p)
	if runtime.GOOS == "windows" {
		return strings.ToLower(p)
	}
	return p
}

func shortID(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s)))[:24] }

func (s *scanner) scan(p Preferences, history []Usage) {
	s.configure(p)
	for _, loc := range s.roots {
		if s.ctx.Err() != nil {
			return
		}
		s.discover(loc)
	}
	s.applyRecords()
	for it, src := range s.checkouts {
		if len(it.Sources) == 0 {
			it.Maintenance = it.Directory
			it.addSource(src)
		}
	}
	list := make([]*Installation, 0, len(s.dirs))
	for _, it := range s.dirs {
		list = append(list, it)
	}
	slices.SortFunc(list, func(a, b *Installation) int {
		if n := strings.Compare(a.Name, b.Name); n != 0 {
			return n
		}
		return strings.Compare(a.ID, b.ID)
	})
	s.analyze(list)
	s.attribute(history, list)
	sources := map[string]bool{}
	for _, it := range list {
		if s.ctx.Err() != nil {
			return
		}
		if it.Present {
			s.Copies++
			key := sourceKey(it)
			if key == "" {
				key = it.ID
			}
			sources[key] = true
		}
		s.Entrances += len(it.Entries)
		s.Items = append(s.Items, *it)
	}
	s.Skills = len(sources)
}

func (s *scanner) instance(dir, name string) *Installation {
	key := pathKey(dir)
	if it := s.dirs[key]; it != nil {
		return it
	}
	it := &Installation{ID: shortID(key), Name: name, Original: name, Directory: dir, Baseline: "未核验"}
	s.dirs[key] = it
	return it
}

func (s *scanner) register(it *Installation, loc location, path, link string) {
	s.paths[pathKey(path)] = it
	if it.Scope == "" || it.Scope == "library" && loc.agent != "" {
		it.Scope = loc.scope
		it.Project = loc.project
	}
	if loc.agent != "" {
		e := Entrance{loc.agent, path, loc.project, loc.scope, link}
		if !slices.ContainsFunc(it.Entries, func(x Entrance) bool {
			return x.Agent == e.Agent && pathKey(x.Path) == pathKey(e.Path) && x.Scope == e.Scope
		}) {
			it.Entries = append(it.Entries, e)
		}
	}
	// A junction can expose another manager's files inside a checkout.
	// A project lock also takes precedence over the enclosing Git origin.
	if loc.repo != "" && it.Present && pathKey(path) == pathKey(it.Directory) {
		rel, _ := filepath.Rel(loc.project, path)
		s.checkouts[it] = Evidence{Repo: loc.repo, Path: filepath.ToSlash(rel), Origin: ".git/config", Kind: "git", Manager: "Git"}
	}
}

func (it *Installation) addSource(e Evidence) {
	if !slices.Contains(it.Sources, e) {
		it.Sources = append(it.Sources, e)
	}
}

// Do not trust a previously scanned path after a directory or parent was
// swapped for a junction. Never traverse a remote volume supplied by a link.
func plainDir(dir string) bool {
	if !localPath(dir) {
		return false
	}
	_, err := checkDirectory(dir)
	return err == nil
}
