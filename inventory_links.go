package main

import (
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Deliberately parse local Markdown destinations, not arbitrary commands or
// prose. No HTML, image loading, or remote resolution is involved.
var suiteLink = regexp.MustCompile(`\[[^\]\n]*\]\(\s*(?:<([^>]+)>|([^\s)]+))`)

func suiteTargets(markdown string) []string {
	var links []string
	var fence string
	for _, line := range strings.Split(markdown, "\n") {
		trim := strings.TrimSpace(line)
		if fence != "" {
			if strings.HasPrefix(trim, fence) && strings.Trim(trim, fence[:1]) == "" {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(trim, "~~~") || strings.HasPrefix(trim, "```") {
			fence = trim[:len(trim)-len(strings.TrimLeft(trim, trim[:1]))]
			continue
		}
		if strings.HasPrefix(line, "    ") || strings.HasPrefix(line, "\t") {
			continue
		}
		for _, m := range suiteLink.FindAllStringSubmatchIndex(line, -1) {
			if m[0] > 0 && line[m[0]-1] == '!' || strings.Count(line[:m[0]], "`")%2 != 0 {
				continue
			}
			start, end := m[2], m[3]
			if start < 0 {
				start, end = m[4], m[5]
			}
			target, _, _ := strings.Cut(line[start:end], "#")
			target, err := url.PathUnescape(target)
			if err != nil || strings.ContainsAny(target, ":?\x00") {
				continue
			}
			target = filepath.Clean(filepath.FromSlash(strings.ReplaceAll(target, "\\", "/")))
			if !strings.EqualFold(filepath.Base(target), "SKILL.md") || filepath.IsAbs(target) || target == "SKILL.md" {
				continue
			}
			links = appendDistinct(links, target)
			if len(links) >= 128 {
				return links
			}
		}
	}
	return links
}

func (s *scanner) checkLinks(it *Installation) {
	preview := readSkillFile(it.Directory, "SKILL.md", map[string]bool{}, false)
	if preview.Directory == "" {
		it.issue("permission", "无法读取技能正文，请核对文件及目录权限。")
		return
	}
	if preview.Truncated {
		it.issue("truncated", "技能正文较长，仅检查前 256 KiB 中的引用。")
	}
	roots := []string{it.Directory}
	for _, e := range it.Entries {
		roots = appendDistinct(roots, e.Path)
	}
	for _, link := range suiteTargets(preview.Content) {
		for _, root := range roots {
			if s.ctx.Err() != nil {
				return
			}
			label := filepath.ToSlash(link)
			if len(roots) > 1 {
				label += "（" + root + "）"
			}
			dir := filepath.Dir(filepath.Join(root, link))
			dst := s.paths[pathKey(dir)]
			switch {
			case dst == nil && !s.trusted(dir):
				it.issue("reference-unknown", label+" 超出可信范围，未核验来源。")
			case dst == nil || !dst.Present:
				if dst != nil && slices.ContainsFunc(dst.Issues, func(i Issue) bool { return i.Code != "missing" && i.Code != "broken" && i.Code != "unknown" }) {
					it.issue("reference-unknown", label+" 目标不可读，无法确认来源。")
				} else {
					it.issue("reference-missing", label+" 目标缺失，请核对套件成员及安装名。")
				}
			case uniqueRepo(it) == "" || uniqueRepo(dst) == "":
				it.issue("reference-unknown", label+" 来源未知，请核对目标安装记录。")
			case uniqueRepo(it) != uniqueRepo(dst):
				it.issue("reference-cross", label+" 指向另一来源，请核对旧副本。")
			case sourceKey(it) == "" || sourceKey(dst) == "":
				it.issue("reference-unknown", label+" 仓库内路径不明确，无法核验引用。")
			default:
				_, from, _ := strings.Cut(sourceKey(it), "//")
				_, to, _ := strings.Cut(sourceKey(dst), "//")
				want := path.Dir(path.Join(from, filepath.ToSlash(link)))
				if want != to {
					it.issue("reference-cross", label+" 指向同仓库的其他目录，请核对套件路径。")
				}
			}
		}
	}
}
