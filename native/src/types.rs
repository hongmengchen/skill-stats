use chrono::{DateTime, FixedOffset, Local};
use serde::{Deserialize, Serialize};
use std::collections::BTreeMap;

pub const CODEX: &str = "Codex";
pub const CLAUDE: &str = "Claude Code";
pub const ANTIGRAVITY: &str = "Antigravity";
pub const GRAVITY_FOLDERS: &[&str] = &["antigravity", "antigravity-cli", "antigravity-insiders"];

pub const RISK_CLEAN: &str = "clean";
pub const RISK_INFO: &str = "info";
pub const RISK_WARN: &str = "warn";
pub const RISK_BLOCK: &str = "block";

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "PascalCase", default)]
pub struct Preferences {
    pub codex: String,
    pub claude: String,
    pub antigravity: String,
    pub theme: String,
    pub projects: String,
    pub repositories: String,
    pub magpie: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "PascalCase", default)]
pub struct ScanReport {
    pub sessions: usize,
    pub skipped: usize,
    pub failed: usize,
    pub missing: Vec<String>,
    #[serde(skip_serializing_if = "is_false")]
    pub cancelled: bool,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "PascalCase", default)]
pub struct Filter {
    pub agent: String,
    pub start: String,
    pub end: String,
    pub project: String,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "PascalCase")]
pub struct Usage {
    pub skill: String,
    pub agent: String,
    pub project: String,
    pub source: String,
    pub title: String,
    pub session_group: usize,
    pub at: DateTime<FixedOffset>,
    #[serde(skip)]
    pub file: String,
    #[serde(skip)]
    pub directory: String,
    #[serde(skip)]
    pub session: String,
    #[serde(skip)]
    pub turn: String,
    #[serde(skip)]
    pub evidence: String,
}

impl Usage {
    pub fn local_date(&self) -> String {
        self.at.with_timezone(&Local).format("%Y-%m-%d").to_string()
    }
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "PascalCase")]
pub struct Rank {
    pub skill: String,
    pub count: usize,
    pub codex: usize,
    pub claude: usize,
    pub antigravity: usize,
    pub sessions: usize,
    pub last: DateTime<FixedOffset>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "PascalCase")]
pub struct Stats {
    pub total: usize,
    pub days: usize,
    pub ranks: Vec<Rank>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "PascalCase")]
pub struct SkillPreview {
    pub directory: String,
    pub content: String,
    pub metadata: String,
    pub rendered: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub images: Option<BTreeMap<String, String>>,
    pub by_name: bool,
    pub truncated: bool,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "PascalCase")]
pub struct Issue {
    pub code: String,
    pub message: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "PascalCase")]
pub struct Entrance {
    pub agent: String,
    pub path: String,
    pub project: String,
    pub scope: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub link: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "PascalCase")]
pub struct Evidence {
    pub manager: String,
    pub repo: String,
    pub path: String,
    #[serde(rename = "Ref")]
    pub ref_name: String,
    pub commit: String,
    pub hash: String,
    pub algorithm: String,
    pub kind: String,
    pub origin: String,
    pub dir: String,
    pub from: String,
    pub agents: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "PascalCase")]
pub struct Installation {
    #[serde(rename = "ID")]
    pub id: String,
    pub name: String,
    pub original: String,
    pub directory: String,
    pub project: String,
    pub scope: String,
    pub manager: String,
    pub maintenance: String,
    pub distribution: String,
    pub safe_source: String,
    pub last: String,
    pub baseline: String,
    pub count: usize,
    pub present: bool,
    pub ambiguous: bool,
    pub entries: Vec<Entrance>,
    pub sources: Vec<Evidence>,
    pub issues: Vec<Issue>,
}

impl Installation {
    pub fn add_issue(&mut self, code: &str, message: &str) {
        if self.issues.len() >= 50 {
            return;
        }
        let issue = Issue {
            code: code.to_string(),
            message: message.to_string(),
        };
        if !self.issues.contains(&issue) {
            self.issues.push(issue);
        }
    }

    pub fn add_source(&mut self, e: Evidence) {
        if !self.sources.contains(&e) {
            self.sources.push(e);
        }
    }
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "PascalCase")]
pub struct InventoryReport {
    pub items: Vec<Installation>,
    pub diagnostics: Vec<Issue>,
    pub skills: usize,
    pub copies: usize,
    pub entrances: usize,
    pub historical: usize,
    pub cancelled: bool,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "PascalCase")]
pub struct FileDiff {
    pub added: Vec<String>,
    pub missing: Vec<String>,
    pub changed: Vec<String>,
    pub issues: Vec<Issue>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct SecurityFinding {
    pub rule: String,
    pub severity: String,
    pub category: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub file: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub line: usize,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub snippet: String,
    pub message: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub recommendation: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct SecurityItem {
    pub id: String,
    pub name: String,
    pub directory: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub source: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub manager: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub baseline: String,
    pub risk: String,
    pub findings: Vec<SecurityFinding>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub recommendations: Vec<String>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct SecurityReport {
    pub scanned: usize,
    pub clean: usize,
    pub info: usize,
    pub warn: usize,
    pub block: usize,
    pub cancelled: bool,
    pub items: Vec<SecurityItem>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub guidance: Vec<String>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "PascalCase")]
pub struct OwnedSkill {
    pub name: String,
    pub description: String,
    pub path: String,
    pub content: String,
    pub metadata: String,
    pub rendered: String,
    pub metadata_warning: bool,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(rename_all = "PascalCase")]
pub struct OwnedSnapshot {
    pub repository: String,
    pub revision: String,
    pub fetched_at: DateTime<FixedOffset>,
    pub skills: Vec<OwnedSkill>,
    pub skipped_links: usize,
}

#[derive(Debug, Clone, Copy, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "PascalCase")]
pub struct FileRevision {
    pub volume: u64,
    pub id: u64,
    pub created: i64,
    pub changed: i64,
    pub modified: i64,
    pub size: i64,
}

fn is_false(b: &bool) -> bool {
    !*b
}

fn is_zero(n: &usize) -> bool {
    *n == 0
}
