use crate::config::{profile_file, settings_file, store_json};
use crate::preview::render_skill_markdown;
use crate::types::{OwnedSkill, OwnedSnapshot};
use chrono::Local;
use flate2::read::GzDecoder;
use regex::Regex;
use serde::{Deserialize, Serialize};
use std::collections::HashSet;
use std::fs;
use std::io::{Cursor, Read};
use std::path::PathBuf;
use std::sync::OnceLock;
use std::time::Duration;
use tar::{Archive, EntryType};
use url::Url;

const OWNED_ARCHIVE_LIMIT: usize = 32 << 20;
const OWNED_EXPANDED_LIMIT: u64 = 128 << 20;
const OWNED_CONTENT_LIMIT: usize = 8 << 20;
const OWNED_FILE_LIMIT: u64 = 256 << 10;
const OWNED_ENTRY_LIMIT: usize = 20_000;
const OWNED_SKILL_LIMIT: usize = 1_000;

#[derive(Serialize, Deserialize)]
#[serde(rename_all = "PascalCase")]
struct Binding {
    repository: String,
}

pub fn parse_owned_repository(input: &str) -> Result<String, String> {
    static OWNER: OnceLock<Regex> = OnceLock::new();
    static REPO: OnceLock<Regex> = OnceLock::new();
    let owner_re = OWNER.get_or_init(|| Regex::new(r"^[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?$").unwrap());
    let repo_re = REPO.get_or_init(|| Regex::new(r"^[A-Za-z0-9._-]{1,100}$").unwrap());
    let invalid = || "请输入公开 GitHub 仓库，格式为 owner/repo 或 https://github.com/owner/repo。".to_string();

    let mut raw = input.trim().to_string();
    if raw.contains("://") {
        let u = Url::parse(&raw).map_err(|_| invalid())?;
        if u.scheme() != "https"
            || !u.host_str().is_some_and(|h| h.eq_ignore_ascii_case("github.com"))
            || !u.username().is_empty()
            || u.password().is_some()
            || u.query().is_some()
            || u.fragment().is_some()
        {
            return Err(invalid());
        }
        raw = u.path().trim_start_matches('/').to_string();
    }
    raw = raw.trim_end_matches('/').to_string();
    let parts: Vec<&str> = raw.split('/').collect();
    if parts.len() != 2 {
        return Err(invalid());
    }
    let owner = parts[0];
    let mut repo = parts[1];
    if repo.to_lowercase().ends_with(".git") {
        repo = &repo[..repo.len() - 4];
    }
    if !owner_re.is_match(owner)
        || !repo_re.is_match(repo)
        || repo == "."
        || repo == ".."
        || repo.contains("..")
        || repo.ends_with('.')
    {
        return Err(invalid());
    }
    Ok(format!("{owner}/{repo}"))
}

fn binding_file() -> Result<PathBuf, String> {
    if std::env::var_os("HMCK_V2_ROOT")
        .filter(|s| !s.is_empty())
        .is_some()
    {
        return profile_file("owned-repository.json");
    }
    let s = settings_file()?;
    Ok(s.parent().unwrap_or_else(|| std::path::Path::new("")).join("owned-repository.json"))
}

pub fn owned_binding() -> Result<String, String> {
    let file = binding_file().map_err(|_| "无法读取仓库绑定位置。".to_string())?;
    let data = match fs::read(&file) {
        Ok(d) => d,
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => return Ok(String::new()),
        Err(_) => return Err("无法读取仓库绑定，请检查配置文件权限。".into()),
    };
    if data.len() > 4096 {
        return Err("仓库绑定配置损坏，请重新绑定。".into());
    }
    let b: Binding =
        serde_json::from_slice(&data).map_err(|_| "仓库绑定配置损坏，请重新绑定。".to_string())?;
    parse_owned_repository(&b.repository).map_err(|_| "仓库绑定配置损坏，请重新绑定。".into())
}

pub fn bind_owned_repository(input: &str) -> Result<OwnedSnapshot, String> {
    let repo = parse_owned_repository(input)?;
    let snapshot = fetch_owned(&repo)?;
    let file = binding_file().map_err(|_| "仓库读取成功，但无法保存绑定；请检查配置目录权限。".to_string())?;
    store_json(&file, &Binding { repository: repo }, false)
        .map_err(|_| "仓库读取成功，但无法保存绑定；请检查配置目录权限。".to_string())?;
    Ok(snapshot)
}

pub fn refresh_owned_repository() -> Result<OwnedSnapshot, String> {
    let repo = owned_binding()?;
    if repo.is_empty() {
        return Err("请先绑定公开 GitHub 仓库。".into());
    }
    fetch_owned(&repo)
}

fn fetch_owned(repo: &str) -> Result<OwnedSnapshot, String> {
    let agent = ureq::AgentBuilder::new()
        .timeout(Duration::from_secs(40))
        .redirects(0)
        .build();
    let mut url = format!("https://github.com/{repo}/archive/HEAD.tar.gz");
    let mut data = Vec::new();
    for _ in 0..5 {
        let resp = match agent.get(&url).set("User-Agent", "skill-stats").call() {
            Ok(r) => r,
            Err(ureq::Error::Status(code, _)) => {
                return Err(match code {
                    404 => "仓库不存在或无法公开访问，请检查地址。".into(),
                    403 | 429 => "GitHub 暂时拒绝访问，请稍后重试并确认仓库公开。".into(),
                    _ => format!("GitHub 返回 HTTP {code}，请稍后重试。"),
                });
            }
            Err(_) => return Err("无法连接 GitHub，请检查网络后重试。".into()),
        };
        let status = resp.status();
        if (300..400).contains(&status) {
            let loc = resp
                .header("Location")
                .ok_or_else(|| "不安全的仓库跳转".to_string())?;
            let next = Url::parse(&url)
                .and_then(|base| base.join(loc))
                .map_err(|_| "不安全的仓库跳转".to_string())?;
            let host = next.host_str().unwrap_or("").to_lowercase();
            if next.scheme() != "https"
                || !next.username().is_empty()
                || next.password().is_some()
                || next.port().is_some()
                || (host != "github.com" && host != "codeload.github.com")
            {
                return Err("不安全的仓库跳转".into());
            }
            url = next.to_string();
            continue;
        }
        if status != 200 {
            return Err(format!("GitHub 返回 HTTP {status}，请稍后重试。"));
        }
        if let Some(len) = resp.header("Content-Length").and_then(|s| s.parse::<usize>().ok()) {
            if len > OWNED_ARCHIVE_LIMIT {
                return Err("仓库快照过大，无法读取。".into());
            }
        }
        resp.into_reader()
            .take((OWNED_ARCHIVE_LIMIT + 1) as u64)
            .read_to_end(&mut data)
            .map_err(|_| "仓库快照下载不完整，请重试。".to_string())?;
        if data.len() > OWNED_ARCHIVE_LIMIT {
            return Err("仓库快照过大，无法读取。".into());
        }
        let mut snap = read_owned_archive(&data, repo)?;
        snap.fetched_at = Local::now().fixed_offset();
        return Ok(snap);
    }
    Err("不安全的仓库跳转".into())
}

pub fn read_owned_archive(data: &[u8], repo: &str) -> Result<OwnedSnapshot, String> {
    static REV: OnceLock<Regex> = OnceLock::new();
    let rev_re = REV.get_or_init(|| Regex::new(r"(?i)^[0-9a-f]{40}$").unwrap());
    let invalid = || "仓库快照损坏或包含不安全路径，未更新内容。".to_string();

    let gz = GzDecoder::new(Cursor::new(data));
    let mut limited = gz.take(OWNED_EXPANDED_LIMIT + 1);
    let mut archive = Archive::new(&mut limited);
    let mut snap = OwnedSnapshot {
        repository: repo.to_string(),
        ..Default::default()
    };
    let mut root = String::new();
    let mut seen = HashSet::new();
    let mut entries = 0usize;
    let mut total = 0usize;
    let mut total_rendered = 0usize;

    let entry_iter = archive.entries().map_err(|_| invalid())?;
    for res in entry_iter {
        let mut entry = res.map_err(|_| invalid())?;
        entries += 1;
        if entries > OWNED_ENTRY_LIMIT {
            return Err("仓库文件过多，无法完整读取。".into());
        }
        let etype = entry.header().entry_type();
        if etype == EntryType::XGlobalHeader || etype == EntryType::XHeader {
            continue;
        }
        let path_raw = entry.path().map_err(|_| invalid())?;
        let name = path_raw
            .to_string_lossy()
            .trim_end_matches('/')
            .to_string();
        if name.is_empty() || name.starts_with('/') || name.contains(['\\', '\0', '\r', '\n']) {
            return Err(invalid());
        }
        let parts: Vec<&str> = name.split('/').collect();
        if parts.iter().any(|&p| p == "." || p == ".." || p.is_empty()) {
            return Err(invalid());
        }
        if root.is_empty() {
            root = parts[0].to_string();
            let project = repo.split_once('/').map(|(_, p)| p).unwrap_or("");
            let prefix = format!("{project}-");
            if root.len() > prefix.len()
                && root[..prefix.len()].eq_ignore_ascii_case(&prefix)
                && rev_re.is_match(&root[prefix.len()..])
            {
                snap.revision = root[prefix.len()..].to_lowercase();
            }
        }
        if parts[0] != root {
            return Err(invalid());
        }
        if etype == EntryType::Symlink || etype == EntryType::Link {
            snap.skipped_links += 1;
            continue;
        }
        if parts.len() < 2
            || !parts.last().unwrap().eq_ignore_ascii_case("SKILL.md")
            || !matches!(etype, EntryType::Regular | EntryType::GNUSparse)
        {
            continue;
        }
        if parts.len() > 14 {
            return Err("技能路径过深，无法完整读取仓库。".into());
        }
        let size = entry.header().size().map_err(|_| invalid())?;
        if size > OWNED_FILE_LIMIT
            || total + size as usize > OWNED_CONTENT_LIMIT
            || snap.skills.len() >= OWNED_SKILL_LIMIT
        {
            return Err("技能文件过大或过多，无法完整读取仓库。".into());
        }
        let rel = parts[1..].join("/");
        if !seen.insert(rel.to_lowercase()) {
            return Err(invalid());
        }
        let mut buf = Vec::new();
        entry
            .by_ref()
            .take(OWNED_FILE_LIMIT + 1)
            .read_to_end(&mut buf)
            .map_err(|_| invalid())?;
        if buf.len() as u64 != size {
            return Err(invalid());
        }
        let content = String::from_utf8(buf).map_err(|_| invalid())?;
        if content.starts_with("version https://git-lfs.github.com/spec/v1\n") {
            return Err("技能文件由 Git LFS 管理，暂不支持读取。".into());
        }
        total += content.len();
        let (metadata, rendered, _) = render_skill_markdown(&content);
        total_rendered += rendered.len();
        if total_rendered > OWNED_CONTENT_LIMIT * 2 {
            return Err("技能文件过大或过多，无法完整读取仓库。".into());
        }
        let mut warning = false;
        let mut fm_name = String::new();
        let mut fm_desc = String::new();
        if !metadata.is_empty() {
            #[derive(Deserialize)]
            struct Fm {
                #[serde(default)]
                name: String,
                #[serde(default)]
                description: String,
            }
            match serde_yaml::from_str::<Fm>(&metadata) {
                Ok(fm) => {
                    fm_name = fm.name;
                    fm_desc = fm.description;
                }
                Err(_) => warning = true,
            }
        }
        let mut sname = summary_text(&fm_name, 120);
        if sname.is_empty() {
            sname = rel
                .rsplit_once('/')
                .map(|(d, _)| d.rsplit('/').next().unwrap_or(d))
                .unwrap_or_else(|| repo.split_once('/').map(|(_, p)| p).unwrap_or(repo))
                .to_string();
        }
        snap.skills.push(OwnedSkill {
            name: sname,
            description: summary_text(&fm_desc, 300),
            path: rel,
            content,
            metadata,
            rendered,
            metadata_warning: warning,
        });
    }
    if root.is_empty() {
        return Err(invalid());
    }
    snap.skills.sort_by(|a, b| {
        a.name
            .to_lowercase()
            .cmp(&b.name.to_lowercase())
            .then_with(|| a.path.cmp(&b.path))
    });
    Ok(snap)
}

fn summary_text(s: &str, limit: usize) -> String {
    let joined = s.split_whitespace().collect::<Vec<_>>().join(" ");
    let mut chars = joined.char_indices();
    for (i, (pos, _)) in chars.by_ref().enumerate() {
        if i == limit {
            return format!("{}…", &joined[..pos]);
        }
    }
    joined
}
