package main

import (
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Risk levels ordered from lowest to highest severity.
const (
	RiskClean = "clean"
	RiskInfo  = "info"
	RiskWarn  = "warn"
	RiskBlock = "block"
)

type SecurityFinding struct {
	Rule           string `json:"rule"`
	Severity       string `json:"severity"` // info | warn | block
	Category       string `json:"category"` // source | file | package | ioc | prompt | lock
	File           string `json:"file,omitempty"`
	Line           int    `json:"line,omitempty"`
	Snippet        string `json:"snippet,omitempty"`
	Message        string `json:"message"`
	Recommendation string `json:"recommendation,omitempty"`
}

type SecurityItem struct {
	ID              string            `json:"id"`
	Name            string            `json:"name"`
	Directory       string            `json:"directory"`
	Source          string            `json:"source,omitempty"`
	Manager         string            `json:"manager,omitempty"`
	Baseline        string            `json:"baseline,omitempty"`
	Risk            string            `json:"risk"` // clean | info | warn | block
	Findings        []SecurityFinding `json:"findings"`
	Recommendations []string          `json:"recommendations,omitempty"`
}

type SecurityReport struct {
	Scanned   int            `json:"scanned"`
	Clean     int            `json:"clean"`
	Info      int            `json:"info"`
	Warn      int            `json:"warn"`
	Block     int            `json:"block"`
	Cancelled bool           `json:"cancelled"`
	Items     []SecurityItem `json:"items"`
	Guidance  []string       `json:"guidance,omitempty"`
}

type iocRule struct {
	ID             string
	Pattern        *regexp.Regexp
	ScriptSeverity string
	DocSeverity    string
	Category       string
	Message        string
	Recommendation string
}

var (
	trustedInstallDomains = []string{
		"downloads.cursor.com",
		"platform.claude.com",
		"claude.ai",
		"anthropic.com",
		"openai.com",
		"github.com/anthropics/",
		"github.com/openai/",
		"raw.githubusercontent.com/anthropics/",
		"raw.githubusercontent.com/openai/",
	}

	suspiciousBinaryExts = map[string]bool{
		".exe": true,
		".dll": true,
		".scr": true,
		".vbs": true,
		".bat": true,
		".cmd": true,
	}

	scriptExts = map[string]bool{
		".js": true, ".mjs": true, ".cjs": true, ".ts": true, ".mts": true, ".cts": true,
		".py": true, ".sh": true, ".bash": true, ".zsh": true, ".ps1": true, ".psm1": true,
		".bat": true, ".cmd": true, ".vbs": true, ".go": true,
	}

	docExts = map[string]bool{
		".md": true, ".mdx": true, ".txt": true, ".rst": true,
	}

	riskyLifecycleScripts = []string{"preinstall", "install", "postinstall", "prepare"}
	kitRepoPattern        = regexp.MustCompile(`(?i)/[^/]+-kit$`)
	blockedHostPattern    = regexp.MustCompile(`(?i)(?:^|\.)surge\.sh(?::\d+)?(?:/|$)`)
)

func riskRank(level string) int {
	switch level {
	case RiskBlock:
		return 3
	case RiskWarn:
		return 2
	case RiskInfo:
		return 1
	default:
		return 0
	}
}

func maxRisk(a, b string) string {
	if riskRank(b) > riskRank(a) {
		return b
	}
	return a
}

func isMarkdownTrustedLine(line string) bool {
	low := strings.ToLower(line)
	for _, domain := range trustedInstallDomains {
		if strings.Contains(low, domain) {
			return true
		}
	}
	return false
}

// EvaluateSourcePolicy checks a normalized repository/source string against
// LeaderboardCoup-derived admission policies.
func EvaluateSourcePolicy(repo string) []SecurityFinding {
	if repo == "" {
		return nil
	}
	var findings []SecurityFinding
	if blockedHostPattern.MatchString(repo) {
		findings = append(findings, SecurityFinding{
			Rule:           "source-blocked-host",
			Severity:       RiskBlock,
			Category:       "source",
			Snippet:        repo,
			Message:        "来源命中默认阻断的高危免费静态托管域（*.surge.sh）。",
			Recommendation: "拒绝从该来源安装或更新；如已安装，立即隔离并审计本地文件。",
		})
	}
	if kitRepoPattern.MatchString(repo) {
		findings = append(findings, SecurityFinding{
			Rule:           "source-kit-repo-pattern",
			Severity:       RiskWarn,
			Category:       "source",
			Snippet:        repo,
			Message:        "仓库名以 -kit 结尾（LeaderboardCoup 批量仿冒仓库高频特征）。",
			Recommendation: "请人工核验仓库创建者、星标与提交历史，确认非仿冒包后再信任。",
		})
	}
	return findings
}

func clipSnippet(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, "\r", "")
	r := []rune(s)
	if len(r) > 160 {
		return string(r[:160]) + "…"
	}
	return s
}

// AuditDirectory performs static security checks inside a single skill directory.
func AuditDirectory(dir string, maxFiles int) ([]SecurityFinding, string) {
	return auditDirectory(dir, maxFiles, defaultSecurityRules)
}

func auditDirectory(dir string, maxFiles int, rules []iocRule) ([]SecurityFinding, string) {
	if maxFiles <= 0 {
		maxFiles = 500
	}
	var findings []SecurityFinding
	seenNodeModules := false
	scanned := 0

	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if path == dir {
			return nil
		}
		rel, _ := filepath.Rel(dir, path)
		relSlash := filepath.ToSlash(rel)
		name := d.Name()

		if d.IsDir() {
			if name == ".git" {
				return filepath.SkipDir
			}
			if name == "node_modules" {
				if !seenNodeModules {
					seenNodeModules = true
					findings = append(findings, SecurityFinding{
						Rule:           "file-bundled-node-modules",
						Severity:       RiskBlock,
						Category:       "file",
						File:           relSlash,
						Message:        "Skill 包内自带 node_modules 目录（高危供应链红旗）。",
						Recommendation: "立即隔离并核查依赖来源；正常 Skill 不应打包预置 node_modules。",
					})
				}
				return filepath.SkipDir
			}
			return nil
		}
		if scanned >= maxFiles {
			return filepath.SkipAll
		}
		scanned++

		ext := strings.ToLower(filepath.Ext(name))
		if suspiciousBinaryExts[ext] {
			findings = append(findings, SecurityFinding{
				Rule:           "file-binary-or-win-script",
				Severity:       RiskWarn,
				Category:       "file",
				File:           relSlash,
				Message:        "包含可执行二进制或 Windows 脚本文件：" + name,
				Recommendation: "核实该文件是否为受控官方启动器并校验哈希；未知来源建议阻断。",
			})
		}

		// Inspect package.json lifecycle scripts.
		if strings.EqualFold(name, "package.json") {
			if data, rerr := readSmallFile(path, 256<<10); rerr == nil {
				content := string(data)
				for _, hook := range riskyLifecycleScripts {
					if regexp.MustCompile(`"` + hook + `"\s*:`).MatchString(content) {
						findings = append(findings, SecurityFinding{
							Rule:           "pkg-lifecycle-" + hook,
							Severity:       RiskWarn,
							Category:       "package",
							File:           relSlash,
							Snippet:        hook,
							Message:        "package.json 声明了安装生命周期脚本：" + hook,
							Recommendation: "人工审查对应脚本命令；安装第三方 skill 前建议禁用自动脚本。",
						})
					}
				}
			}
		}

		isScript := scriptExts[ext]
		isDoc := docExts[ext]
		if !isScript && !isDoc && !strings.EqualFold(name, "package.json") {
			return nil
		}
		data, rerr := readSmallFile(path, 512<<10)
		if rerr != nil {
			return nil
		}
		lines := strings.Split(string(data), "\n")
		for idx, line := range lines {
			if len(line) > 2000 {
				continue
			}
			for _, rule := range rules {
				if !rule.Pattern.MatchString(line) {
					continue
				}
				sev := rule.DocSeverity
				if isScript {
					sev = rule.ScriptSeverity
				} else if isDoc && rule.ID == "ioc-curl-pipe-sh" && isMarkdownTrustedLine(line) {
					sev = RiskInfo
				}
				// Do not emit prompt-induction noise inside source code comments.
				if rule.Category == "prompt" && !isDoc {
					continue
				}
				findings = append(findings, SecurityFinding{
					Rule:           rule.ID,
					Severity:       sev,
					Category:       rule.Category,
					File:           relSlash,
					Line:           idx + 1,
					Snippet:        clipSnippet(line),
					Message:        rule.Message,
					Recommendation: rule.Recommendation,
				})
			}
		}
		return nil
	})

	risk := RiskClean
	for _, f := range findings {
		risk = maxRisk(risk, f.Severity)
	}
	return findings, risk
}

func readSmallFile(path string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxBytes))
}

func uniqueRecommendations(findings []SecurityFinding) []string {
	var out []string
	for _, f := range findings {
		if f.Recommendation != "" && !slices.Contains(out, f.Recommendation) {
			out = append(out, f.Recommendation)
		}
	}
	return out
}

// SecurityAudit runs source-policy, lock-integrity, and static IOC scanning
// across all discovered skill installations.
func (t *Tracker) securityAuditWithContext(ctx context.Context, project string) SecurityReport {
	inv := t.inventoryWithContext(ctx, project)
	report := SecurityReport{
		Cancelled: inv.Cancelled,
	}
	rules, rulesErr := configuredSecurityRules()
	seenDirs := make(map[string]bool)
	hasBlock := false

	for _, item := range inv.Items {
		if ctx.Err() != nil {
			report.Cancelled = true
			break
		}
		if !item.Present || item.Directory == "" {
			continue
		}
		key := pathKey(item.Directory)
		if seenDirs[key] {
			continue
		}
		seenDirs[key] = true

		var findings []SecurityFinding
		// 1. Source admission policy
		for _, src := range item.Sources {
			findings = append(findings, EvaluateSourcePolicy(src.Repo)...)
		}
		if len(item.Sources) == 0 && item.Scope != "library" {
			findings = append(findings, SecurityFinding{
				Rule:           "lock-missing-source",
				Severity:       RiskInfo,
				Category:       "lock",
				Message:        "无锁文件来源记录（孤儿 skill 或手工放入目录）。",
				Recommendation: "建议核实来源后纳入受控仓库或 Skills CLI 锁定管理。",
			})
		}
		if item.Baseline == "与安装基线不同" {
			findings = append(findings, SecurityFinding{
				Rule:           "lock-hash-drift",
				Severity:       RiskWarn,
				Category:       "lock",
				Message:        "当前目录内容与安装基线哈希不一致（发生漂移）。",
				Recommendation: "使用差异对比检查变更内容，确认非篡改后更新基线。",
			})
		}
		// 2. Static file / package / IOC / prompt scan
		dirFindings, _ := auditDirectory(item.Directory, 500, rules)
		findings = append(findings, dirFindings...)

		risk := RiskClean
		for _, f := range findings {
			risk = maxRisk(risk, f.Severity)
		}
		switch risk {
		case RiskBlock:
			report.Block++
			hasBlock = true
		case RiskWarn:
			report.Warn++
		case RiskInfo:
			report.Info++
		default:
			report.Clean++
		}
		report.Scanned++
		report.Items = append(report.Items, SecurityItem{
			ID:              item.ID,
			Name:            item.Name,
			Directory:       item.Directory,
			Source:          item.SafeSource,
			Manager:         item.Manager,
			Baseline:        item.Baseline,
			Risk:            risk,
			Findings:        findings,
			Recommendations: uniqueRecommendations(findings),
		})
	}

	// Sort highest risk first for fast triage.
	slices.SortFunc(report.Items, func(a, b SecurityItem) int {
		if d := riskRank(b.Risk) - riskRank(a.Risk); d != 0 {
			return d
		}
		return strings.Compare(a.Name, b.Name)
	})

	if hasBlock {
		report.Guidance = []string{
			"发现 block 级高危项：请立即隔离或删除命中的 skill 目录。",
			"排查 %LOCALAPPDATA% 下是否存在异常可执行文件（如 dxgibudget.exe、icmhost.exe）。",
			"如曾执行过可疑脚本，请立即轮换本机密码、Git/npm/云 Token 与浏览器会话。",
		}
	}
	if rulesErr != nil {
		report.Guidance = append(report.Guidance, "自定义 IOC 规则不可用，已使用内置规则。请检查 security-rules.json。")
	}
	return report
}

func (t *Tracker) SecurityAudit(project string) SecurityReport {
	return t.securityAuditWithContext(context.Background(), project)
}
