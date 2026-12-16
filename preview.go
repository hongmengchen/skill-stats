package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

type SkillPreview struct {
	Directory, Content string
	ByName             bool
	Truncated          bool
}

// Only resolve installed skills from the selected records. Never accept a file path from the UI.
func (t *Tracker) Preview(f Filter, skill string) SkillPreview {
	t.mu.RLock()
	homes := t.homes
	t.mu.RUnlock()
	home, err := os.UserHomeDir()
	if err != nil {
		return SkillPreview{}
	}
	plugin, name, scoped := strings.Cut(skill, ":")
	if !scoped {
		name = skill
	}
	if !validName.MatchString(name) || !filepath.IsLocal(name) || strings.ContainsAny(name, "/:\\") || name == "." {
		return SkillPreview{}
	}
	seen := map[string]bool{}
	for _, r := range t.GetHistory(f, skill) {
		base := homes[r.Agent]
		roots := []string{}
		if localPath(r.directory) {
			for _, dir := range []string{".agents", ".agent", ".claude", ".codex", ".gemini"} {
				roots = append(roots, filepath.Join(r.directory, dir, "skills"))
			}
			roots = append(roots, filepath.Join(r.directory, "skills"))
		}
		if r.Agent == antigravity {
			roots = append(roots, filepath.Join(base, "config", "skills"), filepath.Join(base, "antigravity", "skills"), filepath.Join(base, "antigravity", "builtin", "skills"))
		}
		if scoped && !seen[base] && filepath.IsLocal(plugin) && plugin != "." && !strings.ContainsAny(plugin, "/\\:") && localPath(base) {
			seen[base] = true
			cache := filepath.Join(base, "plugins", "cache")
			if markets, err := os.ReadDir(cache); err == nil {
				for _, market := range markets {
					if !market.IsDir() {
						continue
					}
					prefix := filepath.Join(market.Name(), plugin)
					versions, _ := os.ReadDir(filepath.Join(cache, prefix))
					for i := len(versions) - 1; i >= 0; i-- {
						rel := filepath.Join(prefix, versions[i].Name(), "skills", name, "SKILL.md")
						if result := readPreview(cache, rel, seen); result.Directory != "" {
							return result
						}
					}
				}
			}
		}
		roots = append(roots, filepath.Join(base, "skills"), filepath.Join(base, "skills", ".system"), filepath.Join(home, ".agents", "skills"), filepath.Join(home, ".config", "magpie", "library", "skills"))
		hint := filepath.Clean(r.file)
		if filepath.IsLocal(hint) && localPath(r.directory) {
			hint = filepath.Join(r.directory, hint)
		}
		// Only trust the recorded path inside a known skills or plugin installation.
		for _, dir := range append(roots, filepath.Join(base, "plugins", "cache"), filepath.Join(base, "config", "plugins")) {
			if !localPath(dir) || !localPath(hint) {
				continue
			}
			rel, err := filepath.Rel(dir, hint)
			if err == nil && filepath.IsLocal(rel) && strings.EqualFold(filepath.Base(rel), "SKILL.md") && strings.EqualFold(filepath.Base(filepath.Dir(hint)), name) {
				if result := readPreview(dir, rel, seen); result.Directory != "" {
					return result
				}
			}
		}
		for _, dir := range roots {
			if !localPath(dir) {
				continue
			}
			if result := readPreview(dir, filepath.Join(name, "SKILL.md"), seen); result.Directory != "" {
				result.ByName = true
				return result
			}
		}
	}
	return SkillPreview{}
}

func localPath(p string) bool {
	return filepath.IsAbs(p) && !strings.HasPrefix(filepath.ToSlash(p), "//")
}

func readPreview(dir, rel string, seen map[string]bool) SkillPreview {
	file := filepath.Join(dir, rel)
	if seen[file] {
		return SkillPreview{}
	}
	seen[file] = true
	root, err := os.OpenRoot(dir)
	if err != nil {
		return SkillPreview{}
	}
	defer root.Close()
	info, err := root.Stat(rel)
	if err != nil || !info.Mode().IsRegular() {
		return SkillPreview{}
	}
	f, err := root.Open(rel)
	if err != nil {
		return SkillPreview{}
	}
	defer f.Close()
	const limit = 256 << 10
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return SkillPreview{}
	}
	truncated := len(b) > limit
	if truncated {
		end := limit
		for end > 0 && !utf8.RuneStart(b[end]) {
			end--
		}
		b = b[:end]
	}
	return SkillPreview{Directory: filepath.Dir(file), Content: strings.ToValidUTF8(string(b), "�"), Truncated: truncated}
}
