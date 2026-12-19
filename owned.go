package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

const (
	ownedArchiveLimit  = 32 << 20
	ownedExpandedLimit = 128 << 20
	ownedContentLimit  = 8 << 20
	ownedFileLimit     = 256 << 10
	ownedEntryLimit    = 20000
	ownedSkillLimit    = 1000
)

var ownedOwner = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?$`)
var ownedRepo = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
var ownedRevision = regexp.MustCompile(`(?i)^[0-9a-f]{40}$`)

type OwnedSkill struct {
	Name, Description, Path, Content, Metadata, Rendered string
	MetadataWarning                                      bool
}

type OwnedSnapshot struct {
	Repository, Revision string
	FetchedAt            time.Time
	Skills               []OwnedSkill
	SkippedLinks         int
}

type ownedBinding struct{ Repository string }

// Only public GitHub repositories are supported. Never accept a network host
// or a URL component that could redirect a request to an arbitrary service.
func parseOwnedRepository(input string) (string, error) {
	invalid := errors.New("请输入公开 GitHub 仓库，格式为 owner/repo 或 https://github.com/owner/repo。")
	input = strings.TrimSpace(input)
	if strings.Contains(input, "://") {
		u, err := url.Parse(input)
		if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, "github.com") || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" {
			return "", invalid
		}
		input = strings.TrimPrefix(u.Path, "/")
	}
	input = strings.TrimSuffix(input, "/")
	parts := strings.Split(input, "/")
	if len(parts) != 2 {
		return "", invalid
	}
	if strings.HasSuffix(strings.ToLower(parts[1]), ".git") {
		parts[1] = parts[1][:len(parts[1])-4]
	}
	if !ownedOwner.MatchString(parts[0]) || !ownedRepo.MatchString(parts[1]) || parts[1] == "." || parts[1] == ".." || strings.Contains(parts[1], "..") || strings.HasSuffix(parts[1], ".") {
		return "", invalid
	}
	return parts[0] + "/" + parts[1], nil
}

func ownedBindingFile() (string, error) {
	if os.Getenv("HMCK_V2_ROOT") != "" {
		return profileFile("owned-repository.json")
	}
	file, err := settingsFile()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(file), "owned-repository.json"), nil
}

func (t *Tracker) OwnedBinding() (string, error) {
	file, err := ownedBindingFile()
	if err != nil {
		return "", errors.New("无法读取仓库绑定位置。")
	}
	f, err := os.Open(file)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", errors.New("无法读取仓库绑定，请检查配置文件权限。")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil {
		return "", errors.New("无法读取仓库绑定，请检查配置文件权限。")
	}
	var binding ownedBinding
	if len(data) > 4096 || json.Unmarshal(data, &binding) != nil {
		return "", errors.New("仓库绑定配置损坏，请重新绑定。")
	}
	repo, err := parseOwnedRepository(binding.Repository)
	if err != nil {
		return "", errors.New("仓库绑定配置损坏，请重新绑定。")
	}
	return repo, nil
}

func (t *Tracker) BindOwnedRepository(input string) (OwnedSnapshot, error) {
	repo, err := parseOwnedRepository(input)
	if err != nil {
		return OwnedSnapshot{}, err
	}
	snapshot, err := fetchOwned(repo)
	if err != nil {
		return OwnedSnapshot{}, err
	}
	file, err := ownedBindingFile()
	if err != nil || store(file, ownedBinding{Repository: repo}, false) != nil {
		return OwnedSnapshot{}, errors.New("仓库读取成功，但无法保存绑定；请检查配置目录权限。")
	}
	return snapshot, nil
}

func (t *Tracker) RefreshOwnedRepository() (OwnedSnapshot, error) {
	repo, err := t.OwnedBinding()
	if err != nil {
		return OwnedSnapshot{}, err
	}
	if repo == "" {
		return OwnedSnapshot{}, errors.New("请先绑定公开 GitHub 仓库。")
	}
	return fetchOwned(repo)
}

func githubRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 || req.URL.Scheme != "https" || req.URL.User != nil || req.URL.Port() != "" {
		return errors.New("不安全的仓库跳转")
	}
	host := strings.ToLower(req.URL.Hostname())
	if host != "github.com" && host != "codeload.github.com" {
		return errors.New("不安全的仓库跳转")
	}
	return nil
}

func fetchOwned(repo string) (OwnedSnapshot, error) {
	client := &http.Client{Timeout: 40 * time.Second, CheckRedirect: githubRedirect}
	return fetchOwnedArchive(client, "https://github.com/"+repo+"/archive/HEAD.tar.gz", repo)
}

func fetchOwnedArchive(client *http.Client, source, repo string) (OwnedSnapshot, error) {
	req, err := http.NewRequest(http.MethodGet, source, nil)
	if err != nil {
		return OwnedSnapshot{}, errors.New("无法创建仓库请求。")
	}
	req.Header.Set("User-Agent", "skill-stats")
	resp, err := client.Do(req)
	if err != nil {
		return OwnedSnapshot{}, errors.New("无法连接 GitHub，请检查网络后重试。")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return OwnedSnapshot{}, errors.New("仓库不存在或无法公开访问，请检查地址。")
	}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusForbidden {
		return OwnedSnapshot{}, errors.New("GitHub 暂时拒绝访问，请稍后重试并确认仓库公开。")
	}
	if resp.StatusCode != http.StatusOK {
		return OwnedSnapshot{}, fmt.Errorf("GitHub 返回 HTTP %d，请稍后重试。", resp.StatusCode)
	}
	if resp.ContentLength > ownedArchiveLimit {
		return OwnedSnapshot{}, errors.New("仓库快照过大，无法读取。")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, ownedArchiveLimit+1))
	if err != nil {
		return OwnedSnapshot{}, errors.New("仓库快照下载不完整，请重试。")
	}
	if len(data) > ownedArchiveLimit {
		return OwnedSnapshot{}, errors.New("仓库快照过大，无法读取。")
	}
	snapshot, err := readOwnedArchive(data, repo)
	if err != nil {
		return OwnedSnapshot{}, err
	}
	snapshot.FetchedAt = time.Now()
	return snapshot, nil
}

// Read a bounded, single archive in memory; never extract or follow links.
// A successful response always represents one complete commit snapshot.
func readOwnedArchive(data []byte, repo string) (OwnedSnapshot, error) {
	invalid := errors.New("仓库快照损坏或包含不安全路径，未更新内容。")
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return OwnedSnapshot{}, invalid
	}
	defer gz.Close()
	limited := &io.LimitedReader{R: gz, N: ownedExpandedLimit + 1}
	archive := tar.NewReader(limited)
	snapshot := OwnedSnapshot{Repository: repo, Skills: []OwnedSkill{}}
	root := ""
	seen := make(map[string]bool)
	entries, total, totalRendered := 0, 0, 0
	for {
		header, err := archive.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return OwnedSnapshot{}, invalid
		}
		entries++
		if entries > ownedEntryLimit {
			return OwnedSnapshot{}, errors.New("仓库文件过多，无法完整读取。")
		}
		// GitHub prefixes its tarballs with a global PAX metadata header. It is
		// not a repository file and must not be mistaken for the archive root.
		if header.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		name := strings.TrimSuffix(header.Name, "/")
		if !utf8.ValidString(name) || strings.ContainsAny(name, "\\\x00\r\n") || strings.HasPrefix(name, "/") || name == "" || path.Clean(name) != name {
			return OwnedSnapshot{}, invalid
		}
		parts := strings.Split(name, "/")
		if parts[0] == "." || parts[0] == ".." {
			return OwnedSnapshot{}, invalid
		}
		if root == "" {
			root = parts[0]
			_, project, _ := strings.Cut(repo, "/")
			prefix := project + "-"
			if len(root) > len(prefix) && strings.EqualFold(root[:len(prefix)], prefix) && ownedRevision.MatchString(root[len(prefix):]) {
				snapshot.Revision = strings.ToLower(root[len(prefix):])
			}
		}
		if parts[0] != root {
			return OwnedSnapshot{}, invalid
		}
		if header.Typeflag == tar.TypeSymlink || header.Typeflag == tar.TypeLink {
			snapshot.SkippedLinks++
			continue
		}
		if len(parts) < 2 || !strings.EqualFold(parts[len(parts)-1], "SKILL.md") || (header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeRegA) {
			continue
		}
		if len(parts) > 14 {
			return OwnedSnapshot{}, errors.New("技能路径过深，无法完整读取仓库。")
		}
		if header.Size > ownedFileLimit || header.Size < 0 || total+int(header.Size) > ownedContentLimit || len(snapshot.Skills) >= ownedSkillLimit {
			return OwnedSnapshot{}, errors.New("技能文件过大或过多，无法完整读取仓库。")
		}
		relative := strings.Join(parts[1:], "/")
		key := strings.ToLower(relative)
		if seen[key] {
			return OwnedSnapshot{}, invalid
		}
		seen[key] = true
		content, err := io.ReadAll(io.LimitReader(archive, ownedFileLimit+1))
		if err != nil || len(content) != int(header.Size) || !utf8.Valid(content) {
			return OwnedSnapshot{}, invalid
		}
		if bytes.HasPrefix(content, []byte("version https://git-lfs.github.com/spec/v1\n")) {
			return OwnedSnapshot{}, errors.New("技能文件由 Git LFS 管理，暂不支持读取。")
		}
		total += len(content)
		metadata, rendered, _ := renderSkillMarkdown(string(content))
		totalRendered += len(rendered)
		if totalRendered > ownedContentLimit*2 {
			return OwnedSnapshot{}, errors.New("技能文件过大或过多，无法完整读取仓库。")
		}
		skill := OwnedSkill{Path: relative, Content: string(content), Metadata: metadata, Rendered: rendered}
		var frontmatter struct {
			Name        string `yaml:"name"`
			Description string `yaml:"description"`
		}
		if metadata != "" && yaml.Unmarshal([]byte(metadata), &frontmatter) != nil {
			skill.MetadataWarning = true
			frontmatter.Name, frontmatter.Description = "", ""
		}
		skill.Name = summaryText(frontmatter.Name, 120)
		if skill.Name == "" {
			skill.Name = path.Base(path.Dir(relative))
			if skill.Name == "." {
				_, skill.Name, _ = strings.Cut(repo, "/")
			}
		}
		skill.Description = summaryText(frontmatter.Description, 300)
		snapshot.Skills = append(snapshot.Skills, skill)
	}
	if _, err := io.Copy(io.Discard, limited); err != nil || limited.N == 0 || root == "" {
		return OwnedSnapshot{}, invalid
	}
	sort.Slice(snapshot.Skills, func(i, j int) bool {
		a, b := snapshot.Skills[i], snapshot.Skills[j]
		if !strings.EqualFold(a.Name, b.Name) {
			return strings.ToLower(a.Name) < strings.ToLower(b.Name)
		}
		return a.Path < b.Path
	})
	return snapshot, nil
}

func summaryText(value string, limit int) string {
	value = strings.Join(strings.Fields(value), " ")
	characters := []rune(value)
	if len(characters) > limit {
		return string(characters[:limit]) + "…"
	}
	return value
}
