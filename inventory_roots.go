package main

import (
	"bufio"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// Inspect components in order so that neither broken links nor junctions
// to remote or unselected locations cause a read through the link.
var errLinked = errors.New("linked component")

func checkDirectory(dir string) (string, error) {
	if !localPath(dir) {
		return "", os.ErrInvalid
	}
	rest := strings.TrimPrefix(filepath.Clean(dir), filepath.VolumeName(dir))
	cur := filepath.VolumeName(dir) + string(filepath.Separator)
	for _, part := range strings.Split(rest, string(filepath.Separator)) {
		if part == "" {
			continue
		}
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if err != nil {
			return cur, err
		}
		if fi.Mode()&os.ModeSymlink != 0 || isJunction(cur, fi.Mode()) {
			return cur, errLinked
		}
		if !fi.IsDir() || fi.Mode()&os.ModeIrregular != 0 {
			return cur, os.ErrInvalid
		}
	}
	return cur, nil
}

// Recent Go versions classify Windows mount-point reparse tags as irregular.
func isJunction(path string, mode os.FileMode) bool {
	if mode&os.ModeIrregular == 0 {
		return false
	}
	_, err := os.Readlink(path)
	return err == nil
}

func (s *scanner) reportDir(err error, required bool) {
	switch {
	case errors.Is(err, os.ErrNotExist):
		if required {
			s.warn("missing_root", "所选扫描目录不存在，请检查设置。")
		}
	case errors.Is(err, os.ErrPermission):
		s.warn("permission", "部分目录权限不足，已跳过。")
	case errors.Is(err, errLinked):
		s.warn("linked_root", "扫描根目录包含链接，请选择真实目录核验。")
	default:
		s.warn("invalid_root", "部分目录无法读取，请使用本机绝对路径。")
	}
}

func (s *scanner) addRoot(r location) {
	key := pathKey(r.path) + "\x00" + r.agent + "\x00" + r.scope
	if !s.seenRoots[key] {
		s.seenRoots[key] = true
		s.roots = append(s.roots, r)
	}
}

func (s *scanner) load(root, rel, kind, scope string) {
	if _, err := checkDirectory(root); err != nil {
		s.reportDir(err, false)
		return
	}
	records, issues := readRecords(root, rel, kind)
	for _, v := range issues {
		s.warn(v.Code, v.Message)
	}
	s.records[scope] = append(s.records[scope], records...)
}

// Junctions normally store long paths even when USERPROFILE uses a DOS alias.
func expandBase(dir string) string {
	if runtime.GOOS == "windows" && strings.Contains(dir, "~") && plainDir(dir) {
		if long, err := filepath.EvalSymlinks(dir); err == nil {
			return long
		}
	}
	return dir
}

func (s *scanner) configure(p Preferences) {
	home, err := os.UserHomeDir()
	if err != nil || !localPath(home) {
		s.warn("home", "无法定位本机用户目录。")
		return
	}
	home = expandBase(home)
	shared := filepath.Join(home, ".agents")
	s.addRoot(location{filepath.Join(shared, "skills"), "共享", "global", "", ""})
	s.addRoot(location{filepath.Join(home, ".cursor", "skills"), "Cursor", "global", "", ""})
	s.load(shared, ".skill-lock.json", "global", "global")
	if x := os.Getenv("XDG_STATE_HOME"); x != "" {
		s.load(filepath.Join(x, "skills"), ".skill-lock.json", "global", "global")
	}
	mag := p.Magpie
	if mag == "" {
		config := os.Getenv("XDG_CONFIG_HOME")
		if config == "" {
			config = filepath.Join(home, ".config")
		}
		mag = filepath.Join(config, "magpie")
	}
	mag = expandBase(mag)
	if _, err := checkDirectory(mag); err != nil {
		s.reportDir(err, p.Magpie != "")
	} else {
		s.load(mag, "library.json", "magpie", "magpie")
		s.addRoot(location{filepath.Join(mag, "library", "skills"), "", "library", "", ""})
	}
	homes := agentHomes(p.Codex, p.Claude, p.Antigravity)
	for _, agent := range []string{codex, claude, antigravity} {
		base := expandBase(homes[agent])
		if _, err := checkDirectory(base); err != nil {
			s.reportDir(err, false)
			continue
		}
		add := func(rel string) { s.addRoot(location{filepath.Join(base, rel), agent, "global", "", ""}) }
		add("skills")
		add("skills/.system")
		if agent == antigravity {
			add("config/skills")
			for _, d := range gravityFolders {
				add(d + "/skills")
				add(d + "/builtin/skills")
			}
			s.pluginRoots(filepath.Join(base, "config", "plugins"), agent, 4)
		}
		s.pluginRoots(filepath.Join(base, "plugins", "cache"), agent, 4)
	}
	// Register explicit maintenance roots first when a project is also a library.
	for _, group := range []struct{ text, scope string }{{p.Repositories, "library"}, {p.Projects, "project"}} {
		for _, line := range strings.Split(group.text, "\n") {
			root := strings.TrimSpace(line)
			if root == "" {
				continue
			}
			if len(s.roots) > 1024 || s.ctx.Err() != nil {
				s.warn("limit", "扫描位置过多，请缩小目录范围。")
				return
			}
			root = expandBase(filepath.Clean(root))
			if !localPath(root) || filepath.Dir(root) == root {
				s.reportDir(os.ErrInvalid, true)
				continue
			}
			if _, err := checkDirectory(root); err != nil {
				s.reportDir(err, true)
				continue
			}
			repo := repositoryOrigin(root)
			if _, loaded := s.records[pathKey(root)]; !loaded {
				s.load(root, "skills-lock.json", "project", pathKey(root))
			}
			if group.scope == "project" {
				for _, a := range []struct{ dir, agent string }{{".agents", "共享"}, {".agent", "共享"}, {".codex", codex}, {".claude", claude}, {".gemini", antigravity}, {".antigravity", antigravity}} {
					s.addRoot(location{filepath.Join(root, a.dir, "skills"), a.agent, "project", root, ""})
				}
			}
			s.addRoot(location{filepath.Join(root, "skills"), "", group.scope, root, repo})
			if group.scope == "library" {
				// An explicitly selected source repository may keep its suite
				// alongside the project code instead of in a top-level skills/.
				s.addRoot(location{filepath.Join(root, ".agents", "skills"), "共享", "project", root, repo})
				// Also accept a selected collection whose children are skill folders.
				s.addRoot(location{root, "", "library", root, repo})
			}
		}
	}
}

// Read only the declared origin. Never execute Git, hooks, or config includes.
func repositoryOrigin(root string) string {
	d, err := os.OpenRoot(root)
	if err != nil {
		return ""
	}
	defer d.Close()
	f, err := d.Open(".git/config")
	if err != nil {
		return ""
	}
	defer f.Close()
	scan := bufio.NewScanner(io.LimitReader(f, 256<<10))
	origin := false
	for scan.Scan() {
		l := strings.TrimSpace(scan.Text())
		if strings.HasPrefix(l, "[") {
			origin = strings.EqualFold(l, "[remote \"origin\"]")
		}
		if k, v, ok := strings.Cut(l, "="); ok && origin && strings.EqualFold(strings.TrimSpace(k), "url") {
			return normalizeRepo(strings.Trim(strings.TrimSpace(v), "\""))
		}
	}
	return ""
}

func (s *scanner) children(dir string) []os.DirEntry {
	if s.ctx.Err() != nil {
		return nil
	}
	if s.budget <= 0 {
		s.warn("limit", "目录项达到上限，请缩小范围。")
		return nil
	}
	f, err := os.Open(dir)
	if err != nil {
		s.reportDir(err, false)
		return nil
	}
	defer f.Close()
	entries, err := f.ReadDir(s.budget + 1)
	if err != nil && err != io.EOF {
		s.reportDir(err, false)
	}
	if len(entries) > s.budget {
		entries = entries[:s.budget]
		s.warn("limit", "目录项达到上限，请缩小范围。")
	}
	s.budget -= len(entries)
	slices.SortFunc(entries, func(a, b os.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return entries
}

func (s *scanner) pluginRoots(dir, agent string, depth int) {
	if depth == 0 || s.ctx.Err() != nil {
		return
	}
	if _, err := checkDirectory(dir); err != nil {
		s.reportDir(err, false)
		return
	}
	for _, entry := range s.children(dir) {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		child := filepath.Join(dir, entry.Name())
		if entry.Name() == "skills" {
			s.addRoot(location{child, agent, "global", "", ""})
		} else {
			s.pluginRoots(child, agent, depth-1)
		}
	}
}
