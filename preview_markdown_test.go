package main

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenderSkillMarkdown(t *testing.T) {
	metadata, rendered, _ := renderSkillMarkdown("---\r\nname: demo\r\ndescription: 测试\r\n---\r\n\r\n# 标题\n\n- [x] 完成\n\n| A | B |\n| - | - |\n| 1 | 2 |\n\n```go\nprintln(1)\n```\n\n<script>alert(1)</script>\n\n[bad](javascript:alert%281%29)")
	if metadata != "name: demo\r\ndescription: 测试" {
		t.Fatalf("unexpected metadata: %q", metadata)
	}
	for _, want := range []string{"<h1>", "<table>", "<input", "checked", "<pre><code", "println(1)"} {
		if !strings.Contains(rendered, want) {
			t.Errorf("rendered Markdown missing %q", want)
		}
	}
	if strings.Contains(rendered, "<script>") || strings.Contains(rendered, `href="javascript:`) {
		t.Fatal("unsafe markup or link was rendered")
	}
}

func TestRenderSkillMarkdownUnclosedFrontmatter(t *testing.T) {
	metadata, rendered, _ := renderSkillMarkdown("---\nname: unfinished\n")
	if metadata != "" || !strings.Contains(rendered, "unfinished") {
		t.Fatal("unclosed frontmatter must remain visible")
	}
}

func TestSkillPreviewImagesStayInsideSkill(t *testing.T) {
	root := t.TempDir()
	skill := filepath.Join(root, "demo")
	if err := os.Mkdir(skill, 0700); err != nil {
		t.Fatal(err)
	}
	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+b2xkAAAAASUVORK5CYII=")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{filepath.Join(root, "outside.png"), filepath.Join(skill, "a b.png")} {
		if err := os.WriteFile(file, png, 0600); err != nil {
			t.Fatal(err)
		}
	}
	content := "# 示例\n\n![本地](a%20b.png)\n![越界](../outside.png)\n![外部](https://invalid.example/p.png)\n"
	if err := os.Symlink(filepath.Join(root, "outside.png"), filepath.Join(skill, "linked.png")); err == nil {
		content += "![链接](linked.png)\n"
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	p := readPreview(root, filepath.Join("demo", "SKILL.md"), map[string]bool{})
	if len(p.Images) != 1 || !strings.HasPrefix(p.Images["a b.png"], "data:image/png;base64,") {
		t.Fatalf("only the local image should be embedded: %v", p.Images)
	}
	if !strings.Contains(p.Rendered, `src="a%20b.png"`) {
		t.Fatal("escaped image URL should match the embedded asset")
	}
}
