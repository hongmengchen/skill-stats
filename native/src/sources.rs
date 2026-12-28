use crate::fs_guard::check_directory;
use crate::types::{Evidence, Issue};
use regex::Regex;
use serde_json::{Map, Value};
use std::collections::HashSet;
use std::fs::{self, File};
use std::io::Read;
use std::path::Path;
use std::sync::OnceLock;
use url::Url;

const MAX_SOURCE_BYTES: usize = 8 << 20;
const MAX_SOURCE_RECORDS: usize = 10_000;

#[derive(Debug, Clone, Default)]
pub struct InstallRecord {
    pub name: String,
    pub original: String,
    pub agents: Vec<String>,
    pub evidence: Evidence,
    pub pending: bool,
    pub missing: bool,
}

fn source_name_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"^[\p{L}\p{N}_@.+-]{1,200}$").unwrap())
}

fn source_agent_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"^[\p{L}\p{N}][\p{L}\p{N}_. -]{0,99}$").unwrap())
}

fn source_path_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"^[\p{L}\p{N}_./+~ -]+$").unwrap())
}

fn source_host_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"^[a-z0-9][a-z0-9._-]*$").unwrap())
}

fn source_hex_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"^[a-fA-F0-9]{4,128}$").unwrap())
}

fn all_digits(s: &str) -> bool {
    !s.is_empty() && s.bytes().all(|b| b.is_ascii_digit())
}

pub fn normalize_repo(raw: &str) -> String {
    let mut raw = raw.trim().to_string();
    if raw.len() > 4096 || raw.starts_with('/') || raw.contains(['\\', '\r', '\n', '\t']) {
        return String::new();
    }
    if let Some(i) = raw.find(['?', '#']) {
        raw.truncate(i);
    }
    if !raw.contains("://") {
        let (first, rest) = raw.split_once('/').unwrap_or((raw.as_str(), ""));
        if let Some((host, part)) = first.split_once(':') {
            if host.len() > 1 && (host.contains('@') || (host.contains('.') && !all_digits(part))) {
                raw = format!("ssh://{host}/{part}/{rest}");
            } else if host.len() > 1 && all_digits(part) {
                raw = format!("https://{raw}");
            } else {
                return String::new();
            }
        } else if first.contains('.') {
            raw = format!("https://{raw}");
        } else if raw.trim_end_matches('/').matches('/').count() == 1 {
            raw = format!("https://github.com/{raw}");
        } else {
            return String::new();
        }
    }
    let Ok(u) = Url::parse(&raw) else {
        return String::new();
    };
    let Some(host_raw) = u.host_str() else {
        return String::new();
    };
    let mut host = host_raw.to_lowercase();
    if !source_host_re().is_match(&host) {
        let unbracketed = host.trim_start_matches('[').trim_end_matches(']');
        if unbracketed.parse::<std::net::IpAddr>().is_err() {
            return String::new();
        }
        host = format!("[{unbracketed}]");
    }
    let default_port = match u.scheme() {
        "https" => 443,
        "http" => 80,
        "ssh" | "git+ssh" => 22,
        "git" => 9418,
        _ => return String::new(),
    };
    if let Some(port) = u.port() {
        if port == 0 {
            return String::new();
        }
        if port != default_port {
            host = format!("{host}:{port}");
        }
    }
    let repo = u
        .path()
        .trim_matches('/')
        .strip_suffix(".git")
        .unwrap_or_else(|| u.path().trim_matches('/'));
    if !source_path_re().is_match(repo) {
        return String::new();
    }
    let cleaned = clean_posix_path(repo);
    if cleaned != repo || repo == "." || repo == ".." || repo.starts_with("../") {
        return String::new();
    }
    format!("{host}/{repo}")
}

fn clean_posix_path(s: &str) -> String {
    let mut parts = Vec::new();
    for part in s.split('/') {
        match part {
            "" | "." => continue,
            ".." => {
                if parts.is_empty() || *parts.last().unwrap() == ".." {
                    parts.push("..");
                } else {
                    parts.pop();
                }
            }
            p => parts.push(p),
        }
    }
    if parts.is_empty() {
        ".".to_string()
    } else {
        parts.join("/")
    }
}

pub fn record_name(s: &str) -> String {
    if s == "." || s == ".." || !source_name_re().is_match(s) {
        return String::new();
    }
    s.to_string()
}

fn record_path(s: &str) -> String {
    let s = s.replace('\\', "/");
    if s.len() > 1024
        || !source_path_re().is_match(&s)
        || s.starts_with('/')
        || s.split('/').any(|p| p == "..")
    {
        return String::new();
    }
    let cleaned = clean_posix_path(&s);
    if cleaned
        .rsplit('/')
        .next()
        .is_some_and(|b| b.eq_ignore_ascii_case("SKILL.md"))
    {
        return cleaned
            .rsplit_once('/')
            .map(|(d, _)| d.to_string())
            .unwrap_or_else(|| ".".to_string());
    }
    cleaned
}

fn record_dir(s: &str) -> String {
    let mut p = s.replace('\\', "/");
    if p.len() > 4096 || p.starts_with("//") || p.contains("://") {
        return String::new();
    }
    let bytes = p.as_bytes();
    if bytes.len() >= 3 && bytes[1] == b':' && bytes[2] == b'/' && bytes[0].is_ascii_alphabetic() {
        p = p[2..].to_string();
    }
    if !source_path_re().is_match(&p) {
        return String::new();
    }
    s.to_string()
}

fn record_hint(s: &str) -> String {
    let d = record_dir(s);
    if !d.is_empty() {
        return d;
    }
    normalize_repo(s)
}

fn record_agents(groups: &[Vec<String>]) -> Vec<String> {
    let mut out = Vec::new();
    let mut seen = HashSet::new();
    for g in groups {
        for a in g {
            if source_agent_re().is_match(a) && seen.insert(a.clone()) {
                out.push(a.clone());
            }
        }
    }
    out
}

fn record_evidence(manager: &str, origin: &str, kind: &str, dir: &str, ref_s: &str, commit: &str) -> Evidence {
    let mut e = Evidence {
        manager: manager.to_string(),
        origin: origin.to_string(),
        kind: record_name(kind),
        path: record_path(dir),
        ..Default::default()
    };
    if ref_s.len() <= 256
        && source_path_re().is_match(ref_s)
        && !ref_s.starts_with('/')
        && !ref_s.contains("..")
    {
        e.ref_name = ref_s.to_string();
    }
    if commit.len() <= 64 && source_hex_re().is_match(commit) {
        e.commit = commit.to_string();
    }
    e
}

fn record_hash(e: &mut Evidence, digest: &str, mut algorithm: &str) {
    if !source_hex_re().is_match(digest) {
        return;
    }
    if digest.len() != 64 && (algorithm == "skills-computed-sha256" || algorithm == "magpie-sha256")
    {
        algorithm = "unknown";
    }
    e.hash = digest.to_lowercase();
    e.algorithm = algorithm.to_string();
}

fn string_field(obj: &Map<String, Value>, key: &str) -> String {
    obj.get(key)
        .and_then(Value::as_str)
        .unwrap_or("")
        .to_string()
}

fn string_vec_field(obj: &Map<String, Value>, key: &str) -> Vec<String> {
    obj.get(key)
        .and_then(Value::as_array)
        .map(|arr| {
            arr.iter()
                .filter_map(Value::as_str)
                .map(str::to_string)
                .collect()
        })
        .unwrap_or_default()
}

pub fn magpie_record(raw: &Value, origin: &str) -> Option<InstallRecord> {
    let obj = raw.as_object()?;
    let name = string_field(obj, "name");
    if record_name(&name).is_empty() {
        return None;
    }
    let called = string_field(obj, "called");
    let commit = string_field(obj, "commit");
    let hash = string_field(obj, "hash");
    let from = string_field(obj, "from");
    let pending = obj.get("pending").and_then(Value::as_bool).unwrap_or(false);
    let missing = match obj.get("missing") {
        None | Some(Value::Null) => false,
        Some(Value::Bool(b)) => *b,
        Some(Value::Array(arr)) => !arr.is_empty(),
        _ => return None,
    };
    let agents = record_agents(&[string_vec_field(obj, "agents")]);
    let src = obj.get("source").and_then(Value::as_object);
    let s_kind = src.map(|s| string_field(s, "kind")).unwrap_or_default();
    let s_repo = src.map(|s| string_field(s, "repo")).unwrap_or_default();
    let s_path = src.map(|s| string_field(s, "path")).unwrap_or_default();
    let s_ref = src.map(|s| string_field(s, "ref")).unwrap_or_default();
    let s_dir = src.map(|s| string_field(s, "dir")).unwrap_or_default();

    let mut e = record_evidence("Magpie", origin, &s_kind, &s_path, &s_ref, &commit);
    e.dir = record_dir(&s_dir);
    e.from = record_hint(&from);
    if matches!(s_kind.as_str(), "github" | "gitlab" | "gitea" | "git" | "") {
        e.repo = normalize_repo(&s_repo);
    }
    let algo = if pending || missing {
        "magpie-sync"
    } else {
        "magpie-sha256"
    };
    record_hash(&mut e, &hash, algo);

    Some(InstallRecord {
        name,
        original: record_name(&called),
        agents,
        evidence: e,
        pending,
        missing,
    })
}

pub fn lock_record(name: &str, raw: &Value, origin: &str, kind: &str, version: i64) -> Option<InstallRecord> {
    if record_name(name).is_empty() {
        return None;
    }
    let obj = raw.as_object()?;
    let source = string_field(obj, "source");
    let source_url = string_field(obj, "sourceUrl");
    let source_type = string_field(obj, "sourceType");
    let skill_name = string_field(obj, "skillName");
    let skill_path = string_field(obj, "skillPath");
    let ref_s = string_field(obj, "ref");
    let commit = string_field(obj, "commit");
    let computed_hash = string_field(obj, "computedHash");
    let computed_scope = string_field(obj, "computedHashScope");
    let folder_hash = string_field(obj, "skillFolderHash");
    let content_hash = string_field(obj, "contentHash");
    let agents = record_agents(&[
        string_vec_field(obj, "agents"),
        string_vec_field(obj, "installedAgents"),
    ]);

    let mut e = record_evidence("Skills CLI", origin, &source_type, &skill_path, &ref_s, &commit);
    match source_type.as_str() {
        "local" => e.dir = record_dir(&source),
        "github" | "gitlab" | "git" | "" => {
            if !source_url.is_empty() {
                e.repo = normalize_repo(&source_url);
            } else {
                let mut src = source.clone();
                let first = src.split('/').next().unwrap_or("");
                if !first.contains([':', '@', '.']) {
                    match source_type.as_str() {
                        "gitlab" if !first.is_empty() => src = format!("https://gitlab.com/{src}"),
                        "git" => src.clear(),
                        _ => {}
                    }
                }
                e.repo = normalize_repo(&src);
            }
        }
        _ => {}
    }

    if kind == "project" && !computed_hash.is_empty() {
        let algo = if version == 2 && computed_scope.is_empty() {
            "skills-computed-sha256"
        } else if version == 2 && computed_scope == "skill-file" {
            "skills-file-sha256"
        } else if version == 1 {
            "skills-legacy-sha256"
        } else {
            "skills-computed-unknown"
        };
        record_hash(&mut e, &computed_hash, algo);
    } else if !folder_hash.is_empty() {
        record_hash(&mut e, &folder_hash, "skills-folder");
    } else if !content_hash.is_empty() {
        record_hash(&mut e, &content_hash, "skills-content");
    }

    Some(InstallRecord {
        name: name.to_string(),
        original: record_name(&skill_name),
        agents,
        evidence: e,
        ..Default::default()
    })
}

pub fn read_records(root: &Path, rel: &str, kind: &str) -> (Vec<InstallRecord>, Vec<Issue>) {
    let origin = rel.replace('\\', "/");
    let origin_base = origin.rsplit('/').next().unwrap_or(rel);
    let fail = |code: &str, msg: &str| (vec![], vec![Issue { code: code.into(), message: msg.into() }]);

    if check_directory(root).is_err() {
        return (vec![], vec![]);
    }
    let rel_path = Path::new(rel);
    if !crate::fs_guard::is_relative_safe(rel_path) {
        return fail("source-read", "无法读取技能来源配置，请检查路径和访问权限。");
    }
    let full = root.join(rel_path);
    let meta = match fs::symlink_metadata(&full) {
        Ok(m) => m,
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => return (vec![], vec![]),
        Err(_) => return fail("source-read", "无法读取技能来源配置，请检查路径和访问权限。"),
    };
    if crate::fs_guard::is_linked(&full, &meta) || !meta.is_file() {
        return fail("source-read", "技能来源配置不是普通文件。");
    }
    let Ok(f) = File::open(&full) else {
        return fail("source-read", "无法读取技能来源配置，请检查路径和访问权限。");
    };
    let mut data = Vec::new();
    if f.take((MAX_SOURCE_BYTES + 1) as u64).read_to_end(&mut data).is_err() {
        return fail("source-read", "无法读取技能来源配置，请检查路径和访问权限。");
    }
    if data.len() > MAX_SOURCE_BYTES {
        return fail("source-limit", "技能来源配置超过大小限制。");
    }
    let slice = data.strip_prefix(&[0xEF, 0xBB, 0xBF]).unwrap_or(&data);
    let Ok(doc) = serde_json::from_slice::<Value>(slice) else {
        return fail("source-invalid", "技能来源配置损坏或格式不受支持。");
    };
    let Some(doc_obj) = doc.as_object() else {
        return fail("source-invalid", "技能来源配置损坏或格式不受支持。");
    };
    let version = doc_obj.get("version").and_then(Value::as_i64).unwrap_or(0);
    let Some(skills) = doc_obj.get("skills") else {
        return fail("source-invalid", "技能来源配置损坏或格式不受支持。");
    };
    if kind == "magpie" && skills.is_null() {
        return (vec![], vec![]);
    }

    let mut records = Vec::new();
    let mut issues = Vec::new();
    let mut bad_entry = false;

    if kind == "magpie" {
        let Some(arr) = skills.as_array() else {
            return fail("source-invalid", "技能来源配置损坏或格式不受支持。");
        };
        for (n, raw) in arr.iter().enumerate() {
            if n >= MAX_SOURCE_RECORDS {
                issues.push(Issue {
                    code: "source-limit".into(),
                    message: "技能来源记录过多，仅显示部分记录。".into(),
                });
                break;
            }
            if let Some(rec) = magpie_record(raw, origin_base) {
                records.push(rec);
            } else {
                bad_entry = true;
            }
        }
    } else {
        let Some(map) = skills.as_object() else {
            return fail("source-invalid", "技能来源配置损坏或格式不受支持。");
        };
        for (n, (name, raw)) in map.iter().enumerate() {
            if n >= MAX_SOURCE_RECORDS {
                issues.push(Issue {
                    code: "source-limit".into(),
                    message: "技能来源记录过多，仅显示部分记录。".into(),
                });
                break;
            }
            if let Some(rec) = lock_record(name, raw, origin_base, kind, version) {
                records.push(rec);
            } else {
                bad_entry = true;
            }
        }
    }

    if bad_entry {
        issues.push(Issue {
            code: "source-entry".into(),
            message: "已跳过格式不受支持的技能来源记录。".into(),
        });
    }
    (records, issues)
}
