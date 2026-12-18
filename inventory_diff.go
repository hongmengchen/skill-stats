package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	skillsComputedSHA = "skills-computed-sha256" // skills-lock.json v2, whole folder
	magpieSHA         = "magpie-sha256"          // library skill.hash, not own
	digestMaxEntries  = 2048
	digestMaxBytes    = 32 << 20
	digestMaxDepth    = 32
)

var (
	digestCancelled = Issue{"cancelled", "已取消目录核验。"}
	digestLimit     = Issue{"digest-limit", "目录超过核验上限（2048 项、32 MiB 或 32 层），无法完整比较。"}
	digestReadError = Issue{"digest-read", "无法完整读取目录，请检查文件是否变动及读取权限。"}
	digestLink      = Issue{"digest-link", "目录中存在链接或特殊文件，已停止核验，未读取链接目标。"}
)

func compareFolders(ctx context.Context, left, right string) FileDiff {
	a, problem := digestFolder(ctx, left, "")
	if problem.Code != "" {
		return FileDiff{Issues: []Issue{problem}}
	}
	b, problem := digestFolder(ctx, right, "")
	if problem.Code != "" {
		return FileDiff{Issues: []Issue{problem}}
	}
	var diff FileDiff
	for name, sum := range b.files {
		if old, ok := a.files[name]; !ok {
			diff.Added = append(diff.Added, name)
		} else if old != sum {
			diff.Changed = append(diff.Changed, name)
		}
	}
	for name := range a.files {
		if _, ok := b.files[name]; !ok {
			diff.Missing = append(diff.Missing, name)
		}
	}
	slices.Sort(diff.Added)
	slices.Sort(diff.Missing)
	slices.Sort(diff.Changed)
	return diff
}

func checkBaseline(ctx context.Context, item Installation) (string, []Issue) {
	const unknown = "未核验"
	for _, issue := range item.Issues {
		switch issue.Code {
		case "pending", "missing":
			return unknown, nil
		}
	}
	// The lock reader labels only supported folder hashes. A commit, a
	// legacy v1 hash or a SKILL.md-only hash cannot verify this directory.
	var algorithm, expected string
	for _, source := range item.Sources {
		if source.Algorithm != skillsComputedSHA && source.Algorithm != magpieSHA {
			continue
		}
		if len(source.Hash) != sha256.Size*2 {
			continue
		}
		if _, err := hex.DecodeString(source.Hash); err != nil {
			continue
		}
		if algorithm != "" && (algorithm != source.Algorithm || !strings.EqualFold(expected, source.Hash)) {
			return unknown, []Issue{{"baseline-conflict", "存在多份不同的安装基线，无法确定应使用哪一份。"}}
		}
		algorithm, expected = source.Algorithm, source.Hash
	}
	if algorithm == "" {
		return unknown, nil
	}
	current, problem := digestFolder(ctx, item.Directory, algorithm)
	if problem.Code != "" {
		return unknown, []Issue{problem}
	}
	if strings.EqualFold(current.hash, expected) {
		return "与安装基线一致", nil
	}
	// Magpie hashes after rewriting the installed name. The original YAML
	// quoting and whitespace cannot reliably be reconstructed from an alias.
	if item.Original != "" && item.Name != "" && item.Original != item.Name {
		return unknown, []Issue{{"baseline-alias", "安装名与原名不同，无法排除改名对摘要的影响。"}}
	}
	return "与安装基线不同", []Issue{{"baseline-different", "与安装基线不同，请对照配套文件和 SKILL.md。"}}
}

type folderDigest struct {
	files map[string][sha256.Size]byte
	hash  string
}

type digestEntry struct {
	path string
	info os.FileInfo
}

// An empty algorithm requests a raw, per-file comparison. Never compare
// partial results: an unreadable subtree would look like a deletion.
func digestFolder(ctx context.Context, dir, algorithm string) (folderDigest, Issue) {
	var result folderDigest
	if ctx.Err() != nil {
		return result, digestCancelled
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return result, digestReadError
	}
	if info.Mode().Type() != os.ModeDir {
		return result, digestLink
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return result, digestReadError
	}
	defer root.Close()
	var files []digestEntry
	remaining := digestMaxEntries
	var size int64
	// Magpie uses filepath.WalkDir order (sorted siblings, depth first).
	var walk func(string, os.FileInfo, int) Issue
	walk = func(rel string, expected os.FileInfo, depth int) Issue {
		if depth > digestMaxDepth {
			return digestLimit
		}
		d, err := root.Open(rel)
		if err != nil {
			return digestReadError
		}
		if opened, err := d.Stat(); err != nil || !os.SameFile(opened, expected) {
			d.Close()
			return digestReadError
		}
		names, err := d.Readdirnames(remaining + 1)
		d.Close()
		if err != nil && err != io.EOF {
			return digestReadError
		}
		remaining -= len(names)
		if remaining < 0 {
			return digestLimit
		}
		slices.Sort(names)
		for _, name := range names {
			if ctx.Err() != nil {
				return digestCancelled
			}
			path := filepath.Join(rel, name)
			if !utf8.ValidString(name) || strings.ContainsAny(name, "\\:") || !filepath.IsLocal(path) {
				return digestReadError
			}
			fi, err := root.Lstat(path)
			if err != nil {
				return digestReadError
			}
			if skipDigestEntry(algorithm, name, fi.IsDir()) {
				continue
			}
			switch fi.Mode().Type() {
			case os.ModeDir:
				if issue := walk(path, fi, depth+1); issue.Code != "" {
					return issue
				}
			case 0:
				if fi.Size() < 0 || fi.Size() > digestMaxBytes-size {
					return digestLimit
				}
				size += fi.Size()
				files = append(files, digestEntry{filepath.ToSlash(path), fi})
			default:
				return digestLink
			}
		}
		return Issue{}
	}
	if issue := walk(".", info, 0); issue.Code != "" {
		return result, issue
	}
	if algorithm == skillsComputedSHA {
		slices.SortFunc(files, func(a, b digestEntry) int { return strings.Compare(a.path, b.path) })
	} else if algorithm == "" {
		result.files = make(map[string][sha256.Size]byte, len(files))
	}
	h := sha256.New()
	for _, file := range files {
		data, problem := readDigestFile(ctx, root, file)
		if problem.Code != "" {
			return folderDigest{}, problem
		}
		switch algorithm {
		case skillsComputedSHA: // vercel-labs/skills src/skills/hash.ts
			if !bytes.ContainsRune(data, 0) && bytes.Contains(data, []byte("\r\n")) {
				data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
			}
			fmt.Fprintf(h, "%s\x00%d\x00", file.path, len(data))
			h.Write(data)
		case magpieSHA: // yetone/magpie internal/library/skillcheck.go hashWalk
			fmt.Fprintf(h, "file %s %d\n", file.path, len(data))
			h.Write(data)
		default:
			result.files[file.path] = sha256.Sum256(data)
		}
	}
	if ctx.Err() != nil {
		return folderDigest{}, digestCancelled
	}
	if algorithm != "" {
		result.hash = hex.EncodeToString(h.Sum(nil))
	}
	return result, Issue{}
}

func skipDigestEntry(algorithm, name string, dir bool) bool {
	switch algorithm {
	case skillsComputedSHA:
		return name == "metadata.json" || dir && (name == ".git" || name == "__pycache__" || name == "__pypackages__")
	case magpieSHA:
		return name == ".git" || name == ".magpie-library" || strings.EqualFold(name, ".DS_Store") ||
			strings.EqualFold(name, "desktop.ini") || strings.EqualFold(name, "Thumbs.db")
	default:
		return name == ".git"
	}
}

func readDigestFile(ctx context.Context, root *os.Root, entry digestEntry) ([]byte, Issue) {
	if ctx.Err() != nil {
		return nil, digestCancelled
	}
	path := filepath.FromSlash(entry.path)
	fi, err := root.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || !os.SameFile(fi, entry.info) {
		return nil, digestReadError
	}
	f, err := root.Open(path)
	if err != nil {
		return nil, digestReadError
	}
	defer f.Close()
	same := func() bool {
		now, err := f.Stat()
		return err == nil && now.Mode().IsRegular() && os.SameFile(now, entry.info) &&
			now.Size() == entry.info.Size() && now.ModTime().Equal(entry.info.ModTime())
	}
	if !same() {
		return nil, digestReadError
	}
	data := make([]byte, entry.info.Size())
	for rest := data; len(rest) > 0; {
		if ctx.Err() != nil {
			return nil, digestCancelled
		}
		n, err := io.ReadFull(f, rest[:min(len(rest), 64<<10)])
		if err != nil {
			return nil, digestReadError
		}
		rest = rest[n:]
	}
	if !same() {
		return nil, digestReadError
	}
	return data, Issue{}
}
