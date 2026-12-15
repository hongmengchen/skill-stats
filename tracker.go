package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type cachedFile struct {
	size     int64
	modified time.Time
	data     transcript
}

type Tracker struct {
	scanMu  sync.Mutex
	cache   map[string]cachedFile
	mu      sync.RWMutex
	records []Usage
}

type ScanReport struct {
	Sessions, Skipped, Failed int
	Missing                   []string
}

func roots(customCodex, customClaude string) map[string][]string {
	home, _ := os.UserHomeDir()
	if customCodex == "" {
		customCodex = os.Getenv("CODEX_HOME")
		if customCodex == "" {
			customCodex = filepath.Join(home, ".codex")
		}
	}
	if customClaude == "" {
		customClaude = os.Getenv("CLAUDE_CONFIG_DIR")
		if customClaude == "" {
			customClaude = filepath.Join(home, ".claude")
		}
	}
	return map[string][]string{
		codex:  {filepath.Join(customCodex, "sessions"), filepath.Join(customCodex, "archived_sessions")},
		claude: {filepath.Join(customClaude, "projects")},
	}
}

func (t *Tracker) Scan(customCodex, customClaude string) ScanReport {
	t.scanMu.Lock()
	defer t.scanMu.Unlock()
	report := ScanReport{Missing: []string{}}
	next := make(map[string]cachedFile)
	sessions := map[string]bool{}
	var records []Usage
	dirs := roots(customCodex, customClaude)
	for _, agent := range []string{codex, claude} {
		present := false
		for _, root := range dirs[agent] {
			filepath.WalkDir(root, func(file string, d fs.DirEntry, err error) error {
				if err != nil {
					if file != root || !os.IsNotExist(err) {
						report.Failed++
					}
					return nil
				}
				if d.IsDir() {
					present = true
					return nil
				}
				if !d.Type().IsRegular() || !strings.EqualFold(filepath.Ext(file), ".jsonl") {
					return nil
				}
				info, err := d.Info()
				if err != nil {
					report.Failed++
					return nil
				}
				key := agent + "/" + file
				entry, ok := t.cache[key]
				if !ok || entry.size != info.Size() || !entry.modified.Equal(info.ModTime()) {
					f, err := os.Open(file)
					if err != nil {
						report.Failed++
						return nil
					}
					data, err := parse(f, agent, file)
					f.Close()
					if err != nil {
						report.Failed++
						return nil
					}
					entry = cachedFile{info.Size(), info.ModTime(), data}
				}
				next[key] = entry
				sessions[agent+"/"+entry.data.session] = true
				report.Skipped += entry.data.skipped
				records = append(records, entry.data.usages...)
				return nil
			})
		}
		if !present {
			report.Missing = append(report.Missing, agent)
		}
	}
	t.cache = next
	report.Sessions = len(sessions)
	sort.SliceStable(records, func(i, j int) bool { return records[i].At.Before(records[j].At) })
	seen := map[[3]string]bool{}
	calls := map[[3]string]bool{}
	unique := records[:0]
	for _, r := range records {
		key := [3]string{r.Agent, r.turn, r.Skill}
		call := [3]string{r.Agent, r.evidence, r.Skill}
		duplicate := seen[key] || r.evidence != "" && calls[call]
		if r.evidence != "" {
			calls[call] = true
		}
		seen[key] = true
		if !duplicate {
			unique = append(unique, r)
		}
	}
	t.mu.Lock()
	t.records = unique
	t.mu.Unlock()
	return report
}

type Filter struct{ Agent, Start, End, Project string }

func (f Filter) matches(r Usage) bool {
	if f.Project != "" {
		if r.directory == "" {
			return false
		}
		a, b := filepath.Clean(f.Project), filepath.Clean(r.directory)
		if a != b && !(os.PathSeparator == 92 && strings.EqualFold(a, b)) {
			return false
		}
	}
	day := r.At.Format(time.DateOnly)
	return (f.Agent == "" || f.Agent == r.Agent) && day >= f.Start && (f.End == "" || day <= f.End)
}

type Rank struct {
	Skill                string
	Count, Codex, Claude int
	Last                 time.Time
}

type Stats struct {
	Total, Days int
	Ranks       []Rank
}

func (t *Tracker) GetStats(filter Filter) Stats {
	t.mu.RLock()
	defer t.mu.RUnlock()
	stats := Stats{Ranks: []Rank{}}
	byName := map[string]*Rank{}
	days := map[string]bool{}
	for _, r := range t.records {
		if !filter.matches(r) {
			continue
		}
		stats.Total++
		days[r.At.Format(time.DateOnly)] = true
		rank := byName[r.Skill]
		if rank == nil {
			rank = &Rank{Skill: r.Skill}
			byName[r.Skill] = rank
		}
		rank.Count++
		if r.Agent == codex {
			rank.Codex++
		} else {
			rank.Claude++
		}
		rank.Last = r.At
	}
	stats.Days = len(days)
	for _, rank := range byName {
		stats.Ranks = append(stats.Ranks, *rank)
	}
	sort.Slice(stats.Ranks, func(i, j int) bool {
		a, b := stats.Ranks[i], stats.Ranks[j]
		if a.Count == b.Count {
			return a.Skill < b.Skill
		}
		return a.Count > b.Count
	})
	return stats
}

func (t *Tracker) GetHistory(filter Filter, skill string) []Usage {
	t.mu.RLock()
	defer t.mu.RUnlock()
	result := []Usage{}
	for i := len(t.records) - 1; i >= 0; i-- {
		r := t.records[i]
		if r.Skill == skill && filter.matches(r) {
			result = append(result, r)
		}
	}
	return result
}
