package main

import (
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// A lock identifies distribution, never the editable upstream of a mirror.
func sourceKey(it *Installation) string {
	if uniqueRepo(it) == "" {
		return ""
	}
	key := ""
	for _, e := range it.Sources {
		if e.Repo == "" || e.Path == "" {
			continue
		}
		id := e.Repo + "//" + e.Path
		if key != "" && id != key {
			return ""
		}
		key = id
	}
	return key
}

func uniqueRepo(it *Installation) string {
	repo := ""
	for _, e := range it.Sources {
		if e.Repo == "" {
			continue
		}
		if repo != "" && repo != e.Repo {
			return ""
		}
		repo = e.Repo
	}
	return repo
}

func appendDistinct(list []string, value string) []string {
	if value != "" && !slices.Contains(list, value) {
		return append(list, value)
	}
	return list
}

func (s *scanner) describe(it *Installation) {
	var managers, sources, labels []string
	for _, e := range it.Sources {
		managers = appendDistinct(managers, e.Manager)
		if e.Repo == "" {
			if e.Dir != "" {
				sources = appendDistinct(sources, e.Dir)
				labels = appendDistinct(labels, "本机目录 "+shortID(e.Dir)[:10])
			}
			continue
		}
		name := e.Repo
		if e.Path != "" {
			name += " / " + e.Path
		}
		sources = appendDistinct(sources, name)
		labels = appendDistinct(labels, "来源 "+shortID(e.Repo)[:10]+" · "+shortID(name)[:10])
	}
	it.Distribution = strings.Join(sources, "；")
	it.Manager = strings.Join(managers, "、")
	it.SafeSource = strings.Join(labels, "；")
	if it.SafeSource == "" {
		it.SafeSource = "未知来源 · " + it.ID[:10]
	}
	if it.Manager == "" {
		it.Manager = "未知"
	}
	if len(managers) > 1 {
		it.issue("managers", "多个工具指向同一目录，请先确认由谁负责更新。")
	}
	if len(sources) > 1 && (sourceKey(it) == "" || uniqueRepo(it) == "") {
		it.issue("conflict", "安装记录中的来源不一致，请核对各份记录。")
	}
	if len(sources) == 0 {
		it.issue("unknown", "来源未知，请核对本机安装记录。")
	}
	if it.Name != it.Original {
		it.issue("alias", "安装名与原名不同，请检查套件内的相对引用。")
	}
	if len(it.Entries) > 0 && slices.Contains([]string{"hmck", "kube-token", "argo-token", "npm-token"}, it.Original) {
		it.issue("potential", "配套 CLI 也可写入技能，存在潜在冲突。请确认更新工具。")
	}
	if it.Present {
		baseline, issues := checkBaseline(s.ctx, *it)
		it.Baseline = baseline
		for _, issue := range issues {
			it.issue(issue.Code, issue.Message)
		}
	}
}

func overlap(a, b *Installation) bool {
	for _, x := range a.Entries {
		for _, y := range b.Entries {
			if x.Project != "" && y.Project != "" && pathKey(x.Project) != pathKey(y.Project) {
				continue
			}
			if x.Agent == y.Agent || x.Agent == "共享" || y.Agent == "共享" {
				return true
			}
		}
	}
	return false
}

func (s *scanner) analyze(items []*Installation) {
	byName := map[string][]*Installation{}
	bySource := map[string][]*Installation{}
	for _, it := range items {
		if s.ctx.Err() != nil {
			return
		}
		s.describe(it)
		if !it.Present {
			continue
		}
		key := sourceKey(it)
		if key != "" {
			bySource[key] = append(bySource[key], it)
		}
		byName[it.Original] = append(byName[it.Original], it)
	}
	for _, it := range items {
		if s.ctx.Err() != nil {
			return
		}
		if !it.Present {
			continue
		}
		key, repo := sourceKey(it), uniqueRepo(it)
		// Only suggest a matching checkout when both repository and path
		// agree. Mirrors with unrelated origins are never inferred.
		if key != "" && it.Maintenance == "" {
			var locations []string
			for _, other := range bySource[key] {
				for _, src := range other.Sources {
					if src.Origin == ".git/config" && other.Maintenance == other.Directory {
						locations = appendDistinct(locations, other.Directory)
					}
				}
			}
			if len(locations) == 1 {
				it.Maintenance = "已选仓库同源目录 · " + locations[0]
			}
		}
		for _, other := range byName[it.Original] {
			if it == other || !overlap(it, other) {
				continue
			}
			if repo != "" && uniqueRepo(other) != "" && repo != uniqueRepo(other) || key != "" && sourceKey(other) != "" && key != sourceKey(other) {
				it.issue("multiple-sources", "同名技能存在不同来源，请确认当前入口。")
				break
			}
		}
		for _, other := range bySource[key] {
			if it != other && overlap(it, other) {
				it.issue("duplicate", "同一来源有多个可见副本，请对比文件并确认使用位置。")
				break
			}
		}
		s.checkLinks(it)
	}
}

// Point-in-time evidence only. Do not split an ambiguous historical call
// between copies or infer which revision was loaded from today's files.
func (s *scanner) attribute(records []Usage, items []*Installation) {
	names := map[string][]*Installation{}
	for _, it := range items {
		if !it.Present {
			continue
		}
		keys := appendDistinct([]string{it.Name}, it.Original)
		for _, e := range it.Entries {
			keys = appendDistinct(keys, filepath.Base(e.Path))
		}
		for _, name := range keys {
			names[name] = append(names[name], it)
		}
	}
	historical := map[string]bool{}
	last := map[*Installation]time.Time{}
	for _, u := range records {
		if s.ctx.Err() != nil {
			return
		}
		historical[u.Skill] = true
		var hit *Installation
		if strings.EqualFold(filepath.Base(u.file), "SKILL.md") {
			path := u.file
			if filepath.IsLocal(path) && localPath(u.directory) {
				path = filepath.Join(u.directory, path)
			}
			if localPath(path) {
				hit = s.paths[pathKey(filepath.Dir(path))]
			}
			// A known path to an old installation cannot identify a new copy.
			if localPath(path) && hit == nil {
				continue
			}
		}
		if hit == nil {
			name := u.Skill
			if _, short, ok := strings.Cut(name, ":"); ok {
				name = short
			}
			var candidates []*Installation
			for _, it := range names[name] {
				for _, e := range it.Entries {
					if e.Agent != u.Agent && e.Agent != "共享" {
						continue
					}
					if e.Project != "" && u.directory != "" {
						rel, err := filepath.Rel(e.Project, u.directory)
						if err != nil || !filepath.IsLocal(rel) {
							continue
						}
					}
					candidates = append(candidates, it)
					break
				}
			}
			if len(candidates) != 1 {
				for _, it := range candidates {
					it.Ambiguous = true
					it.issue("ambiguous", "同名记录归属不确定，请核对会话中的实际路径。")
				}
				continue
			}
			hit = candidates[0]
		}
		if !hit.Present {
			continue
		}
		hit.Count++
		if u.At.After(last[hit]) {
			last[hit] = u.At
			hit.Last = u.At.Format(time.RFC3339)
		}
	}
	s.Historical = len(historical)
}
