package main

import (
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/klauspost/compress/zstd"
)

// Decode directly into the ordinary JSONL parser. Only complete, successful
// reads enter the cache, so the next scan retries broken or rotating files.
func parseFile(ctx context.Context, input io.Reader, file, agent string, size int64) (*transcript, error) {
	logical := file
	if agent == codex && strings.HasSuffix(strings.ToLower(file), ".jsonl.zst") {
		if size == 0 {
			return nil, io.ErrUnexpectedEOF
		}
		stream, err := zstd.NewReader(scanReader{ctx, input}, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxWindow(128<<20), zstd.WithDecoderLowmem(true))
		if err != nil {
			return nil, err
		}
		defer stream.Close()
		input = stream
		logical = file[:len(file)-4]
	}
	data, err := parse(scanReader{ctx, input}, agent, logical)
	if err != nil {
		return nil, err
	}
	return &data, nil
}

type cachedFile struct {
	revision fileRevision
	data     *transcript
}

type Tracker struct {
	indexPath  string
	indexSmall bool
	inventory  inventoryState
	scanMu     sync.Mutex
	cache      map[string]*cachedFile
	mu         sync.RWMutex
	records    []Usage
	homes      map[string]string
}

type ScanReport struct {
	Sessions, Skipped, Failed int
	Missing                   []string
	Cancelled                 bool `json:",omitempty"`
}

func agentHomes(customCodex, customClaude, gemini string) map[string]string {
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
	if gemini == "" {
		base := os.Getenv("GEMINI_CLI_HOME")
		if base == "" {
			base = home
		}
		gemini = filepath.Join(base, ".gemini")
	}
	return map[string]string{codex: customCodex, claude: customClaude, antigravity: gemini}
}

func (t *Tracker) Scan(customCodex, customClaude, gemini string) ScanReport {
	return t.scan(context.Background(), customCodex, customClaude, gemini)
}

func (t *Tracker) scan(ctx context.Context, customCodex, customClaude, gemini string) ScanReport {
	t.scanMu.Lock()
	defer t.scanMu.Unlock()
	report := ScanReport{Missing: []string{}}
	// Do not create a cache on a read-only or empty inventory scan.
	var batch *indexBatch
	open := sync.OnceFunc(func() {
		if t.indexSmall {
			// A long-running worker may outlive a replaced profile directory.
			if file, err := profileFile("scan-v2.sqlite"); err != nil || file != t.indexPath {
				return
			}
		}
		if db := openIndex(t.indexPath); db != nil {
			batch = &indexBatch{db: db}
		}
	})
	defer func() {
		if batch != nil {
			batch.flush()
			batch.db.Close()
		}
	}()
	next := make(map[string]*cachedFile)
	sessions := map[string]bool{}
	var records []Usage
	homes := agentHomes(customCodex, customClaude, gemini)
	dirs := map[string][]string{
		codex:  {filepath.Join(homes[codex], "sessions"), filepath.Join(homes[codex], "archived_sessions")},
		claude: {filepath.Join(homes[claude], "projects")},
	}
	for _, name := range gravityFolders {
		dirs[antigravity] = append(dirs[antigravity], filepath.Join(homes[antigravity], name, "brain"))
	}
	for _, agent := range []string{codex, claude, antigravity} {
		if ctx.Err() != nil {
			return ScanReport{Cancelled: true}
		}
		index := sessionIndex(ctx, agent, homes[agent])
		// Parse independently, then merge in walk order for ties and archived copies.
		var files []string
		var workers sync.WaitGroup
		slots := make(chan struct{}, 3)
		present := false
		for _, root := range dirs[agent] {
			filepath.WalkDir(root, func(file string, d fs.DirEntry, err error) error {
				if ctx.Err() != nil {
					return filepath.SkipAll
				}
				if err != nil {
					if file != root || !os.IsNotExist(err) {
						report.Failed++
					}
					return nil
				}
				if d.IsDir() {
					present = true
					if agent == antigravity && file != root {
						rel, _ := filepath.Rel(root, file)
						parts := strings.Split(rel, string(filepath.Separator))
						if len(parts) > 3 || len(parts) == 2 && d.Name() != ".system_generated" || len(parts) == 3 && d.Name() != "logs" {
							return filepath.SkipDir
						}
					}
					return nil
				}
				compressed := agent == codex && strings.HasSuffix(strings.ToLower(file), ".jsonl.zst")
				if !d.Type().IsRegular() || (!compressed && !strings.EqualFold(filepath.Ext(file), ".jsonl")) {
					return nil
				}
				if agent == antigravity && !gravityLog(file, root) {
					return nil
				}
				info, err := d.Info()
				if err != nil {
					report.Failed++
					return nil
				}
				key := agent + "/" + file
				files = append(files, key)
				var index *indexBatch
				if compressed || info.Size() >= 128<<10 || t.indexSmall && info.Size() > 0 {
					open()
					index = batch
				}
				entry := &cachedFile{}
				next[key] = entry
				previous := t.cache[key]
				slots <- struct{}{}
				workers.Go(func() {
					defer func() { <-slots }()
					*entry, _ = loadLog(ctx, index, file, agent, previous)
				})
				return nil
			})
		}
		workers.Wait()
		if ctx.Err() != nil {
			return ScanReport{Cancelled: true}
		}
		for _, key := range files {
			entry := next[key]
			if entry.data == nil {
				delete(next, key)
				report.Failed++
				continue
			}
			// During rotation prefer the active raw sibling; a broken raw file
			// must not hide a readable compressed copy. Still count decode failures.
			if agent == codex {
				if strings.HasSuffix(strings.ToLower(key), ".jsonl.zst") {
					if raw := next[key[:len(key)-4]]; raw != nil && raw.data != nil && raw.data.hasValidRow {
						continue
					}
				} else if !entry.data.hasValidRow {
					if packed := next[key+".zst"]; packed != nil && packed.data != nil {
						report.Skipped += entry.data.skipped
						continue
					}
				}
			}
			sessions[agent+"/"+entry.data.session] = true
			report.Skipped += entry.data.skipped
			meta := index[entry.data.session]
			for _, r := range entry.data.usages {
				r.Title = meta.title
				if r.Title == "" {
					r.Title = entry.data.title
				}
				if meta.cwd != "" && r.directory == "" {
					r.directory = meta.cwd
					r.Project = projectName(meta.cwd)
				}
				records = append(records, r)
			}
		}
		if !present {
			report.Missing = append(report.Missing, agent)
		}
	}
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
	if ctx.Err() != nil {
		return ScanReport{Cancelled: true}
	}
	t.cache = next
	t.mu.Lock()
	t.records = unique
	t.homes = homes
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
	Skill                                       string
	Count, Codex, Claude, Antigravity, Sessions int
	Last                                        time.Time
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
	sessions := map[[3]string]bool{}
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
		key := [3]string{r.Skill, r.Agent, r.session}
		if !sessions[key] {
			sessions[key] = true
			rank.Sessions++
		}
		switch r.Agent {
		case codex:
			rank.Codex++
		case claude:
			rank.Claude++
		case antigravity:
			rank.Antigravity++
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
	// Query-local group ordinals distinguish identical titles without disclosing thread IDs.
	groups := map[[2]string]int{}
	result := []Usage{}
	for i := len(t.records) - 1; i >= 0; i-- {
		r := t.records[i]
		if r.Skill == skill && filter.matches(r) {
			key := [2]string{r.Agent, r.session}
			if groups[key] == 0 {
				groups[key] = len(groups) + 1
			}
			r.SessionGroup = groups[key]
			result = append(result, r)
		}
	}
	return result
}
