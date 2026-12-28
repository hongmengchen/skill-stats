package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type installRecord struct {
	Name, Original   string
	Agents           []string
	Evidence         Evidence
	Pending, Missing bool
}

const (
	maxSourceBytes   = 8 << 20
	maxSourceRecords = 10000
)

var (
	sourceName  = regexp.MustCompile("^[\\pL\\pN_@.+-]{1,200}$")
	sourceAgent = regexp.MustCompile("^[\\pL\\pN][\\pL\\pN_. -]{0,99}$")
	sourcePath  = regexp.MustCompile("^[\\pL\\pN_./+~ -]+$")
	sourceHost  = regexp.MustCompile("^[a-z0-9][a-z0-9._-]*$")
	sourceHex   = regexp.MustCompile("^[a-fA-F0-9]{4,128}$")
)

// normalizeRepo returns a displayable identity, never a fetch URL. Preserve the
// case of the path: not every Git host treats paths as case-insensitive.
func normalizeRepo(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) > 4096 || strings.HasPrefix(raw, "/") || strings.ContainsAny(raw, "\\\r\n\t") {
		return ""
	}
	if i := strings.IndexAny(raw, "?#"); i >= 0 {
		raw = raw[:i]
	}
	if !strings.Contains(raw, "://") {
		first, rest, _ := strings.Cut(raw, "/")
		host, part, colon := strings.Cut(first, ":")
		switch {
		case colon && len(host) > 1 && (strings.Contains(host, "@") || strings.Contains(host, ".") && !allDigits(part)):
			// SCP-style Git remotes, including git@host:group/subgroup/repo.
			raw = "ssh://" + host + "/" + part + "/" + rest
		case colon && len(host) > 1 && allDigits(part), strings.Contains(first, "."):
			raw = "https://" + raw
		case !colon && strings.Count(strings.TrimRight(raw, "/"), "/") == 1:
			raw = "https://github.com/" + raw
		default:
			return ""
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if !sourceHost.MatchString(host) {
		if net.ParseIP(host) == nil {
			return ""
		}
		host = "[" + host + "]"
	}
	var defaultPort string
	switch u.Scheme {
	case "https":
		defaultPort = "443"
	case "http":
		defaultPort = "80"
	case "ssh", "git+ssh":
		defaultPort = "22"
	case "git":
		defaultPort = "9418"
	default:
		return ""
	}
	if port := u.Port(); port != "" && port != defaultPort {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return ""
		}
		host += ":" + port
	}
	repo := strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git")
	if !sourcePath.MatchString(repo) || path.Clean(repo) != repo || repo == "." || repo == ".." || strings.HasPrefix(repo, "../") {
		return ""
	}
	return host + "/" + repo
}

func allDigits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

func recordName(s string) string {
	if s == "." || s == ".." || !sourceName.MatchString(s) {
		return ""
	}
	return s
}

func recordPath(s string) string {
	s = strings.ReplaceAll(s, "\\", "/")
	if len(s) > 1024 || !sourcePath.MatchString(s) || strings.HasPrefix(s, "/") || slices.Contains(strings.Split(s, "/"), "..") {
		return ""
	}
	s = path.Clean(s)
	if strings.EqualFold(path.Base(s), "SKILL.md") {
		return path.Dir(s)
	}
	return s
}

// Display only. Never resolve or open a path supplied by a manager.
func recordDir(s string) string {
	p := strings.ReplaceAll(s, "\\", "/")
	if len(p) > 4096 || strings.HasPrefix(p, "//") || strings.Contains(p, "://") {
		return ""
	}
	if len(p) >= 3 && p[1:3] == ":/" && strings.ContainsAny(p[:1], "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ") {
		p = p[2:]
	}
	if !sourcePath.MatchString(p) {
		return ""
	}
	return s
}

func recordHint(s string) string {
	// Keep shorthand labels verbatim: a hint doesn't declare a Git host.
	if dir := recordDir(s); dir != "" {
		return dir
	}
	return normalizeRepo(s)
}

func recordAgents(groups ...[]string) []string {
	var agents []string
	seen := make(map[string]bool)
	for _, group := range groups {
		for _, agent := range group {
			if sourceAgent.MatchString(agent) && !seen[agent] {
				agents = append(agents, agent)
				seen[agent] = true
			}
		}
	}
	return agents
}

func recordEvidence(manager, origin, kind, dir, ref, commit string) Evidence {
	e := Evidence{Manager: manager, Origin: origin, Kind: recordName(kind), Path: recordPath(dir)}
	if len(ref) <= 256 && sourcePath.MatchString(ref) && !strings.HasPrefix(ref, "/") && !strings.Contains(ref, "..") {
		e.Ref = ref
	}
	if len(commit) <= 64 && sourceHex.MatchString(commit) {
		e.Commit = commit
	}
	return e
}

func recordHash(e *Evidence, digest, algorithm string) {
	if !sourceHex.MatchString(digest) {
		return
	}
	if len(digest) != 64 && (algorithm == "skills-computed-sha256" || algorithm == "magpie-sha256") {
		algorithm = "unknown"
	}
	e.Hash, e.Algorithm = strings.ToLower(digest), algorithm
}

// Decode only skill metadata. In particular, library.json also holds unrelated
// settings, and neither "from" nor a local folder address identifies a remote.
func magpieRecord(raw json.RawMessage, origin string) (installRecord, bool) {
	var m struct {
		Name, Called, Commit, Hash, From string
		Agents                           []string
		Source                           struct{ Kind, Repo, Path, Ref, Dir string }
		Pending                          bool
		Missing                          json.RawMessage
	}
	if json.Unmarshal(raw, &m) != nil || recordName(m.Name) == "" {
		return installRecord{}, false
	}
	r := installRecord{Name: m.Name, Original: recordName(m.Called), Pending: m.Pending}
	if len(m.Missing) != 0 && json.Unmarshal(m.Missing, &r.Missing) != nil {
		var files []string
		if json.Unmarshal(m.Missing, &files) != nil {
			return installRecord{}, false
		}
		r.Missing = len(files) > 0
	}
	r.Agents = recordAgents(m.Agents)
	s := m.Source
	r.Evidence = recordEvidence("Magpie", origin, s.Kind, s.Path, s.Ref, m.Commit)
	r.Evidence.Dir = recordDir(s.Dir)
	r.Evidence.From = recordHint(m.From)
	if s.Kind == "github" || s.Kind == "gitlab" || s.Kind == "gitea" || s.Kind == "git" || s.Kind == "" {
		r.Evidence.Repo = normalizeRepo(s.Repo)
	}
	algorithm := "magpie-sha256"
	if r.Pending || r.Missing {
		// A sync can carry the other device's hash before fetching its files.
		algorithm = "magpie-sync"
	}
	recordHash(&r.Evidence, m.Hash, algorithm)
	return r, true
}

func lockRecord(name string, raw json.RawMessage, origin, kind string, version int) (installRecord, bool) {
	var l struct {
		Source, SourceURL, SourceType, SkillName, SkillPath, Ref, Commit string
		ComputedHash, ComputedHashScope, SkillFolderHash, ContentHash    string
		Agents, InstalledAgents                                          []string
	}
	if recordName(name) == "" || len(raw) == 0 || raw[0] != '{' || json.Unmarshal(raw, &l) != nil {
		return installRecord{}, false
	}
	e := recordEvidence("Skills CLI", origin, l.SourceType, l.SkillPath, l.Ref, l.Commit)
	switch l.SourceType {
	case "local":
		e.Dir = recordDir(l.Source)
	case "github", "gitlab", "git", "":
		// The CLI may have stripped the hostname from source, especially for SSH.
		e.Repo = normalizeRepo(l.SourceURL)
		if l.SourceURL == "" {
			src := l.Source
			first, _, _ := strings.Cut(src, "/")
			if !strings.ContainsAny(first, ":@.") {
				switch l.SourceType {
				case "gitlab":
					if first != "" {
						src = "https://gitlab.com/" + src
					}
				case "git":
					src = "" // Older generic Git entries may have lost the host.
				}
			}
			e.Repo = normalizeRepo(src)
		}
	}
	switch {
	case kind == "project" && l.ComputedHash != "":
		algorithm := "skills-computed-unknown"
		if version == 2 && l.ComputedHashScope == "" {
			algorithm = "skills-computed-sha256"
		} else if version == 2 && l.ComputedHashScope == "skill-file" {
			algorithm = "skills-file-sha256"
		} else if version == 1 {
			algorithm = "skills-legacy-sha256"
		}
		recordHash(&e, l.ComputedHash, algorithm)
	case l.SkillFolderHash != "":
		// Global locks can hold a Git tree SHA or a computed fallback.
		recordHash(&e, l.SkillFolderHash, "skills-folder")
	case l.ContentHash != "":
		recordHash(&e, l.ContentHash, "skills-content")
	}
	return installRecord{Name: name, Original: recordName(l.SkillName), Agents: recordAgents(l.Agents, l.InstalledAgents), Evidence: e}, true
}

func readRecords(root, rel, kind string) ([]installRecord, []Issue) {
	origin := path.Base(strings.ReplaceAll(rel, "\\", "/"))
	fail := func(code, message string) ([]installRecord, []Issue) {
		return nil, []Issue{{Code: code, Message: message}}
	}
	unreadable := func(err error) ([]installRecord, []Issue) {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return fail("source-read", "无法读取技能来源配置，请检查路径和访问权限。")
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return unreadable(err)
	}
	defer dir.Close()
	info, err := dir.Stat(rel)
	if err != nil {
		return unreadable(err)
	}
	if !info.Mode().IsRegular() {
		return fail("source-read", "技能来源配置不是普通文件。")
	}
	f, err := dir.Open(rel)
	if err != nil {
		return unreadable(err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxSourceBytes+1))
	if err != nil {
		return unreadable(err)
	}
	if len(data) > maxSourceBytes {
		return fail("source-limit", "技能来源配置超过大小限制。")
	}
	var doc struct {
		Version int
		Skills  json.RawMessage
	}
	invalid := func() ([]installRecord, []Issue) {
		return fail("source-invalid", "技能来源配置损坏或格式不受支持。")
	}
	if json.Unmarshal(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), &doc) != nil || len(doc.Skills) == 0 {
		return invalid()
	}
	if kind == "magpie" && bytes.Equal(doc.Skills, []byte("null")) {
		return nil, nil
	}
	// Read the map in file order rather than overwriting duplicate keys.
	dec := json.NewDecoder(bytes.NewReader(doc.Skills))
	open, err := dec.Token()
	if err != nil || (kind == "magpie" && open != json.Delim('[')) ||
		(kind != "magpie" && open != json.Delim('{')) {
		return invalid()
	}
	var records []installRecord
	var issues []Issue
	badEntry := false
	for n := 0; dec.More(); n++ {
		if n >= maxSourceRecords {
			issues = append(issues, Issue{Code: "source-limit", Message: "技能来源记录过多，仅显示部分记录。"})
			break
		}
		var name string
		if kind != "magpie" {
			key, err := dec.Token()
			if err != nil {
				return invalid()
			}
			name, _ = key.(string)
		}
		var raw json.RawMessage
		if dec.Decode(&raw) != nil {
			return invalid()
		}
		var r installRecord
		var ok bool
		if kind == "magpie" {
			r, ok = magpieRecord(raw, origin)
		} else {
			r, ok = lockRecord(name, raw, origin, kind, doc.Version)
		}
		if ok {
			records = append(records, r)
		} else {
			badEntry = true
		}
	}
	if badEntry {
		issues = append(issues, Issue{Code: "source-entry", Message: "已跳过格式不受支持的技能来源记录。"})
	}
	return records, issues
}
