package main

import (
	"bytes"
	"encoding/base64"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
)

type SkillPreview struct {
	Directory, Content, Metadata, Rendered string
	Images                                 map[string]string
	ByName, Truncated                      bool
}

var skillMarkdown = goldmark.New(goldmark.WithExtensions(extension.GFM))

// Keep frontmatter visible as metadata while preserving the original source.
// Raw HTML and unsafe URLs remain disabled in goldmark's default renderer.
func renderSkillMarkdown(source string) (string, string, []string) {
	markdown := strings.TrimPrefix(source, "\ufeff")
	metadata := ""
	if strings.HasPrefix(markdown, "---\n") || strings.HasPrefix(markdown, "---\r\n") {
		first := strings.IndexByte(markdown, '\n') + 1
		for offset := first; offset < len(markdown); {
			next := strings.IndexByte(markdown[offset:], '\n')
			end := len(markdown)
			if next >= 0 {
				end = offset + next
			}
			if strings.TrimSuffix(markdown[offset:end], "\r") == "---" {
				metadata = strings.TrimRight(markdown[first:offset], "\r\n")
				markdown = markdown[end:]
				markdown = strings.TrimPrefix(markdown, "\n")
				break
			}
			if next < 0 {
				break
			}
			offset = end + 1
		}
	}
	input := []byte(markdown)
	document := skillMarkdown.Parser().Parse(text.NewReader(input))
	images := []string{}
	_ = ast.Walk(document, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if image, ok := node.(*ast.Image); entering && ok {
			images = append(images, string(image.Destination))
		}
		return ast.WalkContinue, nil
	})
	var html bytes.Buffer
	if err := skillMarkdown.Renderer().Render(&html, input, document); err != nil {
		return metadata, "", nil
	}
	return metadata, html.String(), images
}

// Only embed small raster images below the already verified skill directory.
// Root.OpenRoot/Open keep symlinks from escaping either trusted boundary.
func previewImages(root *os.Root, skillDir string, images []string) map[string]string {
	dir, err := root.OpenRoot(skillDir)
	if err != nil {
		return nil
	}
	defer dir.Close()
	const maxImages, maxEach, maxTotal = 8, 2 << 20, 4 << 20
	out := map[string]string{}
	total := 0
	for i, source := range images {
		if i >= 64 || len(out) >= maxImages || total >= maxTotal {
			break
		}
		u, err := url.Parse(source)
		if err != nil || u.IsAbs() || u.Host != "" || u.RawQuery != "" || u.Fragment != "" || strings.Contains(u.Path, "\\") {
			continue
		}
		name := filepath.FromSlash(u.Path)
		if !filepath.IsLocal(name) {
			continue
		}
		if _, ok := out[u.Path]; ok {
			continue
		}
		file, err := dir.Open(name)
		if err != nil {
			continue
		}
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxEach || info.Size() > int64(maxTotal-total) {
			file.Close()
			continue
		}
		data, err := io.ReadAll(io.LimitReader(file, maxEach+1))
		file.Close()
		if err != nil || len(data) > maxEach || len(data) > maxTotal-total {
			continue
		}
		kind := http.DetectContentType(data)
		if kind != "image/png" && kind != "image/jpeg" && kind != "image/gif" && kind != "image/webp" {
			continue
		}
		total += len(data)
		out[u.Path] = "data:" + kind + ";base64," + base64.StdEncoding.EncodeToString(data)
	}
	return out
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
	return readSkillFile(dir, rel, seen, true)
}

func readSkillFile(dir, rel string, seen map[string]bool, render bool) SkillPreview {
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
	content := strings.ToValidUTF8(string(b), "�")
	if !render {
		return SkillPreview{Directory: filepath.Dir(file), Content: content, Truncated: truncated}
	}
	metadata, rendered, images := renderSkillMarkdown(content)
	return SkillPreview{Directory: filepath.Dir(file), Content: content, Metadata: metadata, Rendered: rendered,
		Images: previewImages(root, filepath.Dir(rel), images), Truncated: truncated}
}
