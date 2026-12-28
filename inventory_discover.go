package main

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func (s *scanner) trusted(path string) bool {
	if !localPath(path) {
		return false
	}
	for _, r := range s.roots {
		if rel, err := filepath.Rel(r.path, path); err == nil && filepath.IsLocal(rel) && rel != "." {
			return true
		}
	}
	return false
}

// Resolve one link at a time. EvalSymlinks alone would follow a chain before
// the boundary check, including any intermediate paths outside the library.
func (s *scanner) resolve(path string) (string, Issue) {
	seen := map[string]bool{}
	for range 24 {
		if !s.trusted(path) {
			return path, Issue{"outside", "链接越出扫描范围，未读取内容。请添加可信技能目录后重试。"}
		}
		if seen[pathKey(path)] {
			break
		}
		seen[pathKey(path)] = true
		part, err := checkDirectory(path)
		if err == nil {
			return path, Issue{}
		}
		if errors.Is(err, os.ErrPermission) {
			return path, Issue{"permission", "目录权限不足，请检查访问权限。"}
		}
		if !errors.Is(err, errLinked) {
			return path, Issue{"broken", "入口不可用，请核对链接目标。"}
		}
		to, err := os.Readlink(part)
		if err != nil {
			return path, Issue{"broken", "无法读取链接，请核对入口。"}
		}
		if !filepath.IsAbs(to) {
			if filepath.VolumeName(to) != "" || strings.HasPrefix(filepath.ToSlash(to), "/") {
				return path, Issue{"outside", "链接目标未核验。"}
			}
			to = filepath.Join(filepath.Dir(part), to)
		}
		suffix, _ := filepath.Rel(part, path)
		path = filepath.Join(to, suffix)
	}
	return path, Issue{"loop", "检测到链接环或过长的链接链，请检查入口。"}
}

func (s *scanner) discover(loc location) {
	if _, err := checkDirectory(loc.path); err != nil {
		s.reportDir(err, false)
		return
	}
	for _, child := range s.children(loc.path) {
		if s.ctx.Err() != nil {
			return
		}
		path := filepath.Join(loc.path, child.Name())
		junction := isJunction(path, child.Type())
		linked := child.Type()&os.ModeSymlink != 0 || junction
		linkKind := "direct"
		if junction {
			linkKind = "junction"
		} else if linked {
			linkKind = "symlink"
		}
		if strings.HasPrefix(child.Name(), ".") || (!child.IsDir() && !linked) {
			continue
		}
		dir, problem := s.resolve(path)
		if problem.Code != "" {
			it := s.instance(path, child.Name())
			it.Directory = dir
			it.issue(problem.Code, problem.Message)
			s.register(it, loc, path, linkKind)
			continue
		}
		fi, err := os.Lstat(filepath.Join(dir, "SKILL.md"))
		if os.IsNotExist(err) && !linked {
			if loc.agent != "" && strings.HasSuffix(filepath.ToSlash(loc.path), "/skills") {
				// Some plugins namespace skills one level below their skills directory.
				if strings.Contains(filepath.ToSlash(loc.path), "/plugins/") {
					sub := loc
					sub.path = dir
					s.discover(sub)
				}
			}
			continue
		}
		it := s.instance(dir, filepath.Base(dir))
		switch {
		case errors.Is(err, os.ErrPermission):
			it.issue("permission", "无法读取 SKILL.md，请检查权限。")
		case err != nil:
			it.issue("missing", "找不到 SKILL.md，请核对本机安装。")
		case !fi.Mode().IsRegular():
			it.issue("unverified", "SKILL.md 不是普通文件，未读取内容。")
		default:
			it.Present = true
		}
		s.register(it, loc, path, linkKind)
	}
}

func (s *scanner) applyRecords() {
	// A lock without an agent list describes the shared installation. A
	// same-named plugin or separately managed copy is not proof of ownership.
	groups := map[string][]location{}
	for _, loc := range s.roots {
		if loc.scope == "library" && loc.project == "" {
			groups["magpie"] = []location{loc}
			continue
		}
		if loc.agent == "" || filepath.Base(loc.path) != "skills" || strings.Contains(filepath.ToSlash(loc.path), "/plugins/") {
			continue
		}
		scope := "global"
		if loc.scope == "project" {
			scope = pathKey(loc.project)
		}
		groups[scope] = append(groups[scope], loc)
	}
	for _, scope := range slices.Sorted(maps.Keys(groups)) {
		roots := groups[scope]
		for _, r := range s.records[scope] {
			if s.ctx.Err() != nil {
				return
			}
			if !safeName(r.Name) {
				s.warn("invalid_name", "管理记录包含无效技能名，已跳过。")
				continue
			}
			r.Evidence.Agents = strings.Join(r.Agents, "、")
			canonical := filepath.Join(roots[0].path, r.Name)
			targets := []*Installation{}
			if it := s.paths[pathKey(canonical)]; it != nil {
				targets = append(targets, it)
			}
			var copies []*Installation
			for _, loc := range roots[1:] {
				it := s.paths[pathKey(filepath.Join(loc.path, r.Name))]
				if it == nil || slices.Contains(targets, it) {
					continue
				}
				if agentListed(r.Agents, loc.agent) {
					targets = append(targets, it)
				} else if !slices.Contains(copies, it) {
					copies = append(copies, it)
				}
			}
			if len(targets) == 0 && len(r.Agents) == 0 && len(copies) == 1 && directEntry(copies[0], r.Name) {
				targets = copies
			}
			if len(targets) == 0 {
				it := s.instance(canonical, r.Name)
				it.Scope, it.Project = roots[0].scope, roots[0].project
				it.issue("missing", "管理器有记录但未找到对应的安装位置，请核对本机文件。")
				targets = append(targets, it)
			}
			for _, it := range targets {
				if scope == "magpie" || it.Name == filepath.Base(it.Directory) {
					it.Name = r.Name
				}
				if safeName(r.Original) && r.Original != r.Name {
					it.Original = r.Original
				} else if it.Original == filepath.Base(it.Directory) {
					it.Original = it.Name
				}
				it.addSource(r.Evidence)
				if r.Pending {
					it.issue("pending", "管理器标记为待拉取，请在原管理器检查同步。")
				}
				if r.Missing {
					it.issue("missing", "管理器报告文件不完整，请核对本机文件。")
				}
			}
		}
	}
}

func directEntry(it *Installation, name string) bool {
	for _, e := range it.Entries {
		if filepath.Base(e.Path) == name && pathKey(e.Path) == pathKey(it.Directory) {
			return true
		}
	}
	return false
}
func safeName(n string) bool {
	return validName.MatchString(n) && filepath.IsLocal(n) && n != "." && !strings.ContainsAny(n, "/:\\")
}

func agentListed(agents []string, agent string) bool {
	return slices.ContainsFunc(agents, func(a string) bool {
		a = strings.ReplaceAll(strings.ToLower(a), "-", " ")
		return a == strings.ToLower(agent) || agent == claude && a == "claude"
	})
}
