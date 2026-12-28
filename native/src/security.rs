use crate::config::{profile_file, settings_file};
use crate::fs_guard::{path_key, read_small_file};
use crate::stats::Tracker;
use crate::types::{
    SecurityFinding, SecurityItem, SecurityReport, RISK_BLOCK, RISK_CLEAN, RISK_INFO, RISK_WARN,
};
use regex::Regex;
use serde::Deserialize;
use std::collections::HashSet;
use std::path::Path;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, OnceLock};
use walkdir::WalkDir;

const BUNDLED_RULES: &str = include_str!("../../security-rules.json");

const TRUSTED_DOMAINS: &[&str] = &[
    "downloads.cursor.com",
    "platform.claude.com",
    "claude.ai",
    "anthropic.com",
    "openai.com",
    "github.com/anthropics/",
    "github.com/openai/",
    "raw.githubusercontent.com/anthropics/",
    "raw.githubusercontent.com/openai/",
];

const RISKY_LIFECYCLE: &[&str] = &["preinstall", "install", "postinstall", "prepare"];

struct IocRule {
    id: String,
    pattern: Regex,
    script_severity: String,
    doc_severity: String,
    category: String,
    message: String,
    recommendation: String,
}

#[derive(Deserialize)]
struct RulePack {
    version: i32,
    rules: Vec<RawRule>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct RawRule {
    id: String,
    pattern: String,
    script_severity: String,
    doc_severity: String,
    category: String,
    message: String,
    #[serde(default)]
    recommendation: String,
}

fn parse_rules(data: &[u8]) -> Result<Vec<IocRule>, String> {
    let pack: RulePack = serde_json::from_slice(data).map_err(|_| "IOC 规则文件格式无效".to_string())?;
    if pack.version != 1 || pack.rules.is_empty() || pack.rules.len() > 128 {
        return Err("IOC 规则文件格式无效".into());
    }
    let valid_sev = |s: &str| matches!(s, RISK_INFO | RISK_WARN | RISK_BLOCK);
    let mut ids = HashSet::new();
    let mut out = Vec::with_capacity(pack.rules.len());
    for (i, row) in pack.rules.into_iter().enumerate() {
        if row.id.is_empty()
            || row.id.len() > 64
            || !ids.insert(row.id.clone())
            || row.pattern.is_empty()
            || row.pattern.len() > 1024
            || !valid_sev(&row.script_severity)
            || !valid_sev(&row.doc_severity)
            || !matches!(row.category.as_str(), "ioc" | "prompt")
            || row.message.is_empty()
            || row.message.len() > 512
            || row.recommendation.len() > 512
        {
            return Err(format!("第 {} 条 IOC 规则格式无效", i + 1));
        }
        let pattern = Regex::new(&row.pattern)
            .map_err(|_| format!("第 {} 条 IOC 规则表达式无效", i + 1))?;
        if pattern.is_match("") {
            return Err(format!("第 {} 条 IOC 规则表达式无效", i + 1));
        }
        out.push(IocRule {
            id: row.id,
            pattern,
            script_severity: row.script_severity,
            doc_severity: row.doc_severity,
            category: row.category,
            message: row.message,
            recommendation: row.recommendation,
        });
    }
    Ok(out)
}

fn default_rules() -> &'static Vec<IocRule> {
    static RULES: OnceLock<Vec<IocRule>> = OnceLock::new();
    RULES.get_or_init(|| parse_rules(BUNDLED_RULES.as_bytes()).expect("valid bundled rules"))
}

fn configured_rules() -> (Vec<IocRule>, Option<String>) {
    let base = || {
        parse_rules(BUNDLED_RULES.as_bytes()).expect("valid bundled rules")
    };
    let file = if std::env::var_os("HMCK_V2_ROOT")
        .filter(|s| !s.is_empty())
        .is_some()
    {
        profile_file("security-rules.json")
    } else {
        settings_file().map(|s| s.parent().unwrap_or_else(|| Path::new("")).join("security-rules.json"))
    };
    let file = match file {
        Ok(f) => f,
        Err(e) => return (base(), Some(e)),
    };
    let data = match read_small_file(&file, 256 << 10) {
        Ok(d) => d,
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => return (base(), None),
        Err(e) => return (base(), Some(e.to_string())),
    };
    let custom = match parse_rules(&data) {
        Ok(c) => c,
        Err(e) => return (base(), Some(e)),
    };
    let mut merged = base();
    for rule in custom {
        if let Some(pos) = merged.iter().position(|r| r.id == rule.id) {
            merged[pos] = rule;
        } else {
            merged.push(rule);
        }
    }
    (merged, None)
}

fn risk_rank(level: &str) -> u8 {
    match level {
        RISK_BLOCK => 3,
        RISK_WARN => 2,
        RISK_INFO => 1,
        _ => 0,
    }
}

fn max_risk<'a>(a: &'a str, b: &'a str) -> &'a str {
    if risk_rank(b) > risk_rank(a) { b } else { a }
}

fn clip_snippet(s: &str) -> String {
    let cleaned = s.trim().replace('\r', "");
    let mut chars = cleaned.char_indices();
    for (i, (pos, _)) in chars.by_ref().enumerate() {
        if i == 160 {
            return format!("{}…", &cleaned[..pos]);
        }
    }
    cleaned
}

fn evaluate_source_policy(repo: &str) -> Vec<SecurityFinding> {
    if repo.is_empty() {
        return vec![];
    }
    static BLOCKED: OnceLock<Regex> = OnceLock::new();
    static KIT: OnceLock<Regex> = OnceLock::new();
    let blocked = BLOCKED.get_or_init(|| Regex::new(r"(?i)(?:^|\.)surge\.sh(?::\d+)?(?:/|$)").unwrap());
    let kit = KIT.get_or_init(|| Regex::new(r"(?i)/[^/]+-kit$").unwrap());

    let mut out = Vec::new();
    if blocked.is_match(repo) {
        out.push(SecurityFinding {
            rule: "source-blocked-host".into(),
            severity: RISK_BLOCK.into(),
            category: "source".into(),
            snippet: repo.into(),
            message: "来源命中默认阻断的高危免费静态托管域（*.surge.sh）。".into(),
            recommendation: "拒绝从该来源安装或更新；如已安装，立即隔离并审计本地文件。".into(),
            ..Default::default()
        });
    }
    if kit.is_match(repo) {
        out.push(SecurityFinding {
            rule: "source-kit-repo-pattern".into(),
            severity: RISK_WARN.into(),
            category: "source".into(),
            snippet: repo.into(),
            message: "仓库名以 -kit 结尾（LeaderboardCoup 批量仿冒仓库高频特征）。".into(),
            recommendation: "请人工核验仓库创建者、星标与提交历史，确认非仿冒包后再信任。".into(),
            ..Default::default()
        });
    }
    out
}

fn audit_directory(dir: &Path, max_files: usize, rules: &[IocRule]) -> Vec<SecurityFinding> {
    let mut findings = Vec::new();
    let mut seen_node_modules = false;
    let mut scanned = 0usize;

    let walker = WalkDir::new(dir).into_iter().filter_entry(|e| {
        if e.file_type().is_dir() && e.path() != dir {
            let name = e.file_name().to_string_lossy();
            if name == ".git" {
                return false;
            }
            if name == "node_modules" {
                return true; // inspect once then skip descendants below
            }
        }
        true
    });

    for entry in walker.flatten() {
        let path = entry.path();
        if path == dir {
            continue;
        }
        let rel = path
            .strip_prefix(dir)
            .map(|p| p.to_string_lossy().replace('\\', "/"))
            .unwrap_or_default();
        let name = entry.file_name().to_string_lossy();
        if entry.file_type().is_dir() {
            if name == "node_modules" && !seen_node_modules {
                seen_node_modules = true;
                findings.push(SecurityFinding {
                    rule: "file-bundled-node-modules".into(),
                    severity: RISK_BLOCK.into(),
                    category: "file".into(),
                    file: rel,
                    message: "Skill 包内自带 node_modules 目录（高危供应链红旗）。".into(),
                    recommendation: "立即隔离并核查依赖来源；正常 Skill 不应打包预置 node_modules。".into(),
                    ..Default::default()
                });
            }
            continue;
        }
        if rel.starts_with("node_modules/") || rel.contains("/node_modules/") {
            continue;
        }
        if scanned >= max_files {
            break;
        }
        scanned += 1;

        let ext = path
            .extension()
            .and_then(|s| s.to_str())
            .map(|s| format!(".{}", s.to_lowercase()))
            .unwrap_or_default();
        if matches!(ext.as_str(), ".exe" | ".dll" | ".scr" | ".vbs" | ".bat" | ".cmd") {
            findings.push(SecurityFinding {
                rule: "file-binary-or-win-script".into(),
                severity: RISK_WARN.into(),
                category: "file".into(),
                file: rel.clone(),
                message: format!("包含可执行二进制或 Windows 脚本文件：{name}"),
                recommendation: "核实该文件是否为受控官方启动器并校验哈希；未知来源建议阻断。".into(),
                ..Default::default()
            });
        }
        let is_pkg = name.eq_ignore_ascii_case("package.json");
        if is_pkg {
            if let Ok(data) = read_small_file(path, 256 << 10) {
                let text = String::from_utf8_lossy(&data);
                for &hook in RISKY_LIFECYCLE {
                    let re = Regex::new(&format!(r#""{hook}"\s*:"#)).unwrap();
                    if re.is_match(&text) {
                        findings.push(SecurityFinding {
                            rule: format!("pkg-lifecycle-{hook}"),
                            severity: RISK_WARN.into(),
                            category: "package".into(),
                            file: rel.clone(),
                            snippet: hook.into(),
                            message: format!("package.json 声明了安装生命周期脚本：{hook}"),
                            recommendation: "人工审查对应脚本命令；安装第三方 skill 前建议禁用自动脚本。".into(),
                            ..Default::default()
                        });
                    }
                }
            }
        }
        let is_script = matches!(
            ext.as_str(),
            ".js" | ".mjs" | ".cjs" | ".ts" | ".mts" | ".cts" | ".py" | ".sh" | ".bash" | ".zsh" | ".ps1" | ".psm1" | ".bat" | ".cmd" | ".vbs" | ".go"
        );
        let is_doc = matches!(ext.as_str(), ".md" | ".mdx" | ".txt" | ".rst");
        if !is_script && !is_doc && !is_pkg {
            continue;
        }
        let Ok(data) = read_small_file(path, 512 << 10) else {
            continue;
        };
        let content = String::from_utf8_lossy(&data);
        for (idx, line) in content.split('\n').enumerate() {
            if line.len() > 2000 {
                continue;
            }
            for rule in rules {
                if !rule.pattern.is_match(line) {
                    continue;
                }
                if rule.category == "prompt" && !is_doc {
                    continue;
                }
                let mut sev = if is_script {
                    rule.script_severity.as_str()
                } else {
                    rule.doc_severity.as_str()
                };
                if !is_script && is_doc && rule.id == "ioc-curl-pipe-sh" {
                    let low = line.to_lowercase();
                    if TRUSTED_DOMAINS.iter().any(|d| low.contains(d)) {
                        sev = RISK_INFO;
                    }
                }
                findings.push(SecurityFinding {
                    rule: rule.id.clone(),
                    severity: sev.to_string(),
                    category: rule.category.clone(),
                    file: rel.clone(),
                    line: idx + 1,
                    snippet: clip_snippet(line),
                    message: rule.message.clone(),
                    recommendation: rule.recommendation.clone(),
                });
            }
        }
    }
    findings
}

#[cfg(test)]
pub fn audit_skill_dir_for_test(dir: &Path, cancel: &AtomicBool) -> Vec<SecurityFinding> {
    let _ = cancel;
    audit_directory(dir, 500, default_rules())
}

pub fn security_audit(tracker: &Tracker, project: &str, cancel: &Arc<AtomicBool>) -> SecurityReport {
    let inv = tracker.inventory_with_cancel(project, cancel);
    let mut report = SecurityReport {
        cancelled: inv.cancelled,
        ..Default::default()
    };
    let (rules, rules_err) = configured_rules();
    let _ = default_rules();
    let mut seen_dirs = HashSet::new();
    let mut has_block = false;

    for item in inv.items {
        if cancel.load(Ordering::Relaxed) {
            report.cancelled = true;
            break;
        }
        if !item.present || item.directory.is_empty() {
            continue;
        }
        if !seen_dirs.insert(path_key(Path::new(&item.directory))) {
            continue;
        }
        let mut findings = Vec::new();
        for src in &item.sources {
            findings.extend(evaluate_source_policy(&src.repo));
        }
        if item.sources.is_empty() && item.scope != "library" {
            findings.push(SecurityFinding {
                rule: "lock-missing-source".into(),
                severity: RISK_INFO.into(),
                category: "lock".into(),
                message: "无锁文件来源记录（孤儿 skill 或手工放入目录）。".into(),
                recommendation: "建议核实来源后纳入受控仓库或 Skills CLI 锁定管理。".into(),
                ..Default::default()
            });
        }
        if item.baseline == "与安装基线不同" {
            findings.push(SecurityFinding {
                rule: "lock-hash-drift".into(),
                severity: RISK_WARN.into(),
                category: "lock".into(),
                message: "当前目录内容与安装基线哈希不一致（发生漂移）。".into(),
                recommendation: "使用差异对比检查变更内容，确认非篡改后更新基线。".into(),
                ..Default::default()
            });
        }
        findings.extend(audit_directory(Path::new(&item.directory), 500, &rules));

        let mut risk = RISK_CLEAN;
        let mut recs = Vec::new();
        for f in &findings {
            risk = max_risk(risk, &f.severity);
            if !f.recommendation.is_empty() && !recs.contains(&f.recommendation) {
                recs.push(f.recommendation.clone());
            }
        }
        match risk {
            RISK_BLOCK => {
                report.block += 1;
                has_block = true;
            }
            RISK_WARN => report.warn += 1,
            RISK_INFO => report.info += 1,
            _ => report.clean += 1,
        }
        report.scanned += 1;
        report.items.push(SecurityItem {
            id: item.id,
            name: item.name,
            directory: item.directory,
            source: item.safe_source,
            manager: item.manager,
            baseline: item.baseline,
            risk: risk.into(),
            findings,
            recommendations: recs,
        });
    }

    report.items.sort_by(|a, b| {
        risk_rank(&b.risk)
            .cmp(&risk_rank(&a.risk))
            .then_with(|| a.name.cmp(&b.name))
    });

    if has_block {
        report.guidance = vec![
            "发现 block 级高危项：请立即隔离或删除命中的 skill 目录。".into(),
            "排查 %LOCALAPPDATA% 下是否存在异常可执行文件（如 dxgibudget.exe、icmhost.exe）。".into(),
            "如曾执行过可疑脚本，请立即轮换本机密码、Git/npm/云 Token 与浏览器会话。".into(),
        ];
    }
    if rules_err.is_some() {
        report
            .guidance
            .push("自定义 IOC 规则不可用，已使用内置规则。请检查 security-rules.json。".into());
    }
    report
}
