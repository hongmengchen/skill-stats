use crate::config::load_settings;
use crate::security;
use crate::stats::Tracker;
use crate::types::{Filter, Installation, InventoryReport, ANTIGRAVITY, CLAUDE, CODEX};
use chrono::NaiveDate;
use regex::Regex;
use serde_json::{json, Value};
use sha2::{Digest, Sha256};
use std::collections::BTreeSet;
use std::sync::atomic::AtomicBool;
use std::sync::{Arc, OnceLock};

pub const VERSION: &str = env!("CARGO_PKG_VERSION");

const ISSUE_ALLOWLIST: &[&str] = &[
    "settings",
    "home",
    "missing_root",
    "invalid_root",
    "linked_root",
    "limit",
    "permission",
    "cancelled",
    "source-invalid",
    "source-read",
    "source-entry",
    "source-limit",
    "invalid_name",
    "missing",
    "pending",
    "broken",
    "outside",
    "loop",
    "unverified",
    "unavailable",
    "managers",
    "conflict",
    "unknown",
    "alias",
    "potential",
    "multiple-sources",
    "duplicate",
    "ambiguous",
    "truncated",
    "reference-unknown",
    "reference-missing",
    "reference-cross",
    "baseline-conflict",
    "baseline-alias",
    "baseline-different",
    "digest-read",
    "digest-limit",
    "digest-link",
];

fn opaque(kind: &str, value: &Value) -> String {
    let bytes = serde_json::to_vec(value).unwrap_or_default();
    let sum = Sha256::digest(bytes);
    format!("{kind}-{}", &hex::encode(sum)[..24])
}

fn safe_name(s: &str) -> Option<&str> {
    static KEBAB: OnceLock<Regex> = OnceLock::new();
    static LONG_ALNUM: OnceLock<Regex> = OnceLock::new();
    static SECRET_NAME: OnceLock<Regex> = OnceLock::new();
    let kebab = KEBAB.get_or_init(|| Regex::new(r"^[a-z0-9]+(?:-[a-z0-9]+)*$").unwrap());
    let long_alnum = LONG_ALNUM.get_or_init(|| Regex::new(r"[a-z0-9]{32,}").unwrap());
    let secret = SECRET_NAME.get_or_init(|| {
        Regex::new(r"^(?:sk-|glpat-|xox[baprs]-|gh[pousr]-|github-pat-|akia|asia)|(?:^|-)(?:token|secret|password|credential|bearer|api-key)(?:-|$)")
            .unwrap()
    });
    if s.len() > 64 || !kebab.is_match(s) {
        return None;
    }
    if matches!(s, "kube-token" | "argo-token" | "npm-token") {
        return Some(s);
    }
    if long_alnum.is_match(s) || secret.is_match(s) {
        return None;
    }
    Some(s)
}

fn scope_label(s: &str) -> &'static str {
    match s {
        "global" => "global",
        "project" => "project",
        "library" => "library",
        _ => "unknown",
    }
}

fn public_item(it: &Installation) -> Value {
    let id = opaque("copy", &json!(it.id));
    let mut source_ids_set = BTreeSet::new();
    for s in &it.sources {
        if !s.repo.is_empty() && !s.path.is_empty() {
            source_ids_set.insert(opaque("source", &json!([s.repo, s.path])));
        }
    }
    let source_ids: Vec<String> = source_ids_set.into_iter().collect();
    let source_id = if source_ids.len() == 1 {
        source_ids[0].clone()
    } else {
        opaque("local", &json!(id))
    };

    let mut managers_set = BTreeSet::new();
    for m in it.manager.split('、') {
        if matches!(m, "Skills CLI" | "Magpie" | "Git") {
            managers_set.insert(m.to_string());
        }
    }
    for s in &it.sources {
        if matches!(s.manager.as_str(), "Skills CLI" | "Magpie" | "Git") {
            managers_set.insert(s.manager.clone());
        }
    }
    let managers: Vec<String> = managers_set.into_iter().collect();
    let manager_text = if managers.is_empty() {
        "未知".to_string()
    } else {
        managers.join("、")
    };

    let mut issues = Vec::new();
    for iss in &it.issues {
        let code = if ISSUE_ALLOWLIST.contains(&iss.code.as_str()) {
            iss.code.as_str()
        } else {
            "unknown"
        };
        if !issues.contains(&code) {
            issues.push(code);
        }
    }
    if it.ambiguous && !issues.contains(&"ambiguous") {
        issues.push("ambiguous");
    }

    let entries: Vec<Value> = it
        .entries
        .iter()
        .map(|e| {
            let agent = if matches!(e.agent.as_str(), CODEX | CLAUDE | ANTIGRAVITY | "共享") {
                e.agent.as_str()
            } else {
                "unknown"
            };
            let link = if matches!(e.link.as_str(), "direct" | "symlink" | "junction") {
                e.link.as_str()
            } else {
                "unknown"
            };
            json!({
                "agent": agent,
                "scope": scope_label(&e.scope),
                "projectId": if e.project.is_empty() { Value::Null } else { json!(opaque("project", &json!(e.project))) },
                "link": link
            })
        })
        .collect();

    let last = if !it.last.is_empty() && chrono::DateTime::parse_from_rfc3339(&it.last).is_ok() {
        json!(it.last)
    } else {
        Value::Null
    };

    json!({
        "id": id,
        "name": safe_name(&it.name),
        "original": safe_name(&it.original),
        "sourceId": source_id,
        "sourceIds": source_ids,
        "scope": scope_label(&it.scope),
        "projectId": if it.project.is_empty() { Value::Null } else { json!(opaque("project", &json!(it.project))) },
        "manager": manager_text,
        "managers": managers,
        "status": if it.present { "present" } else { "unavailable" },
        "baseline": match it.baseline.as_str() {
            "与安装基线一致" => "match",
            "与安装基线不同" => "different",
            _ => "unverified",
        },
        "last": last,
        "count": it.count,
        "ambiguous": it.ambiguous,
        "entries": entries,
        "issues": issues,
    })
}

fn redacted_inventory(report: &InventoryReport, scan_failed: usize, scan_skipped: usize, issues_only: bool) -> Value {
    let mut diagnostics = Vec::new();
    for iss in &report.diagnostics {
        let code = if ISSUE_ALLOWLIST.contains(&iss.code.as_str()) {
            iss.code.as_str()
        } else {
            "unknown"
        };
        if !diagnostics.contains(&code) {
            diagnostics.push(code);
        }
    }
    if scan_failed > 0 {
        diagnostics.push("history-read");
    }
    if scan_skipped > 0 {
        diagnostics.push("history-skipped");
    }
    let items: Vec<Value> = report
        .items
        .iter()
        .map(public_item)
        .filter(|v| {
            !issues_only
                || v.get("issues")
                    .and_then(Value::as_array)
                    .is_some_and(|a| !a.is_empty())
        })
        .collect();
    json!({
        "schemaVersion": 1,
        "cancelled": report.cancelled,
        "skills": report.skills,
        "copies": report.copies,
        "entrances": report.entrances,
        "historical": report.historical,
        "diagnostics": diagnostics,
        "items": items
    })
}

pub fn run_cli(args: &[String]) -> i32 {
    if args.len() == 1 && args[0] == "--help" {
        println!(
            "skill-stats {VERSION}\nUsage: skill-stats [rank | history --skill NAME | preview --skill NAME | inventory --json [--project DIR] [--issues] | audit --json [--project DIR] | --version --json]"
        );
        return 0;
    }
    if args.iter().any(|a| a == "--version") {
        if args.iter().any(|a| a == "--json") {
            println!("{}", json!({ "id": "skill-stats", "version": VERSION }));
        } else {
            println!("{VERSION}");
        }
        return 0;
    }
    let cmd = args.first().map(String::as_str).unwrap_or("rank");
    if cmd == "help" {
        println!("rank | history --skill NAME | preview --skill NAME [--agent codex|claude|antigravity] [--start YYYY-MM-DD] [--end YYYY-MM-DD] | inventory --json [--project DIR] [--issues] | audit --json [--project DIR]");
        return 0;
    }
    let json_out = args.iter().any(|a| a == "--json");
    let fail = |code: i32, msg: &str| {
        if json_out {
            eprintln!("{}", json!({ "code": code, "error": msg }));
        } else {
            eprintln!("{msg}");
        }
        code
    };

    let mut project = String::new();
    let mut agent = String::new();
    let mut start = String::new();
    let mut end = String::new();
    let mut skill = String::new();
    let mut search = String::new();
    let mut issues_only = false;

    let mut i = if matches!(cmd, "rank" | "history" | "preview" | "inventory" | "audit" | "tui") {
        1
    } else if cmd.starts_with('-') {
        0
    } else {
        return fail(2, "unknown command");
    };
    while i < args.len() {
        match args[i].as_str() {
            "--json" => i += 1,
            "--issues" => {
                if cmd != "inventory" {
                    return fail(2, "invalid option");
                }
                issues_only = true;
                i += 1;
            }
            "--project" | "--agent" | "--start" | "--end" | "--skill" | "--search" => {
                let flag = args[i].as_str();
                let Some(val) = args.get(i + 1) else {
                    return fail(2, "missing option value");
                };
                if val.contains(['\n', '\r']) {
                    return fail(2, "invalid option value");
                }
                match flag {
                    "--project" => project = val.clone(),
                    "--agent" => agent = val.clone(),
                    "--start" => start = val.clone(),
                    "--end" => end = val.clone(),
                    "--skill" => skill = val.clone(),
                    "--search" => search = val.clone(),
                    _ => {}
                }
                i += 2;
            }
            _ => return fail(2, "invalid option"),
        }
    }

    if !project.is_empty() {
        let p = std::path::PathBuf::from(&project);
        if p.is_relative() {
            if let Ok(cwd) = std::env::current_dir() {
                project = cwd.join(p).to_string_lossy().into_owned();
            }
        }
    }

    let tracker = Arc::new(Tracker::new());
    let cancel = Arc::new(AtomicBool::new(false));
    let prefs = load_settings("", "").unwrap_or_default();

    match cmd {
        "inventory" => {
            if !json_out {
                return fail(2, "inventory requires --json");
            }
            let scan = tracker.scan_with_cancel(&prefs.codex, &prefs.claude, &prefs.antigravity, &cancel);
            let report = tracker.inventory_with_cancel(&project, &cancel);
            println!("{}", redacted_inventory(&report, scan.failed, scan.skipped, issues_only));
            if report.cancelled { 130 } else { 0 }
        }
        "audit" => {
            if !json_out {
                return fail(2, "audit requires --json");
            }
            let report = security::security_audit(&tracker, &project, &cancel);
            println!("{}", serde_json::to_string(&report).unwrap_or_default());
            if report.cancelled { 130 } else { 0 }
        }
        "tui" => fail(2, "tui requires an interactive terminal"),
        "rank" | "history" | "preview" => {
            let mapped_agent = match agent.to_lowercase().as_str() {
                "" | "all" => "",
                "codex" => CODEX,
                "claude" | "claude code" => CLAUDE,
                "antigravity" => ANTIGRAVITY,
                _ => return fail(2, "agent: codex | claude | antigravity"),
            };
            for d in [&start, &end] {
                if !d.is_empty() && NaiveDate::parse_from_str(d, "%Y-%m-%d").is_err() {
                    return fail(2, "invalid date");
                }
            }
            if !start.is_empty() && !end.is_empty() && start > end {
                return fail(2, "invalid range");
            }
            if matches!(cmd, "history" | "preview") && skill.is_empty() {
                return fail(2, "--skill required");
            }
            let scan = tracker.scan_with_cancel(&prefs.codex, &prefs.claude, &prefs.antigravity, &cancel);
            if scan.failed > 0 {
                eprintln!("读取失败 {} 项，请检查日志或压缩文件后重新扫描。", scan.failed);
            }
            let f = Filter {
                project,
                agent: mapped_agent.into(),
                start,
                end,
            };
            match cmd {
                "preview" => {
                    let p = tracker.preview(&f, &skill);
                    println!("{}", serde_json::to_string(&p).unwrap_or_default());
                }
                "history" => {
                    let h = tracker.get_history(&f, &skill);
                    println!("{}", serde_json::to_string(&h).unwrap_or_default());
                }
                _ => {
                    let mut st = tracker.get_stats(&f);
                    if !search.is_empty() {
                        let q = search.to_lowercase();
                        st.ranks.retain(|r| r.skill.to_lowercase().contains(&q));
                    }
                    println!("{}", serde_json::to_string(&st).unwrap_or_default());
                }
            }
            0
        }
        _ => fail(2, "unknown command"),
    }
}
