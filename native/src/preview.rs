use crate::fs_guard::{local_path, open_under_root, user_home_dir};
use crate::parse::valid_name_re;
use crate::stats::Tracker;
use crate::types::{Filter, SkillPreview, ANTIGRAVITY, GRAVITY_FOLDERS};
use base64::Engine;
use pulldown_cmark::{html, Event, Options, Parser, Tag, TagEnd};
use std::collections::{BTreeMap, HashSet};
use std::fs;
use std::path::{Path, PathBuf};
use url::Url;

const MAX_PREVIEW_BYTES: usize = 256 << 10;

pub fn render_skill_markdown(source: &str) -> (String, String, Vec<String>) {
    let md = source.strip_prefix('\u{feff}').unwrap_or(source);
    let mut metadata = String::new();
    let mut body = md;

    if md.starts_with("---\n") || md.starts_with("---\r\n") {
        let first = md.find('\n').unwrap_or(0) + 1;
        let mut offset = first;
        while offset < md.len() {
            let next = md[offset..].find('\n').map(|i| offset + i);
            let end = next.unwrap_or(md.len());
            if md[offset..end].trim_end_matches('\r') == "---" {
                metadata = md[first..offset].trim_end_matches(['\r', '\n']).to_string();
                body = md[end..].strip_prefix('\n').unwrap_or(&md[end..]);
                break;
            }
            match next {
                Some(n) => offset = n + 1,
                None => break,
            }
        }
    }

    let mut options = Options::empty();
    options.insert(Options::ENABLE_TABLES);
    options.insert(Options::ENABLE_STRIKETHROUGH);
    options.insert(Options::ENABLE_TASKLISTS);

    let mut images = Vec::new();
    let events: Vec<Event> = Parser::new_ext(body, options)
        .filter_map(|ev| match ev {
            // Never render raw HTML from untrusted SKILL.md files.
            Event::Html(_) | Event::InlineHtml(_) => None,
            Event::Start(Tag::Image {
                link_type,
                dest_url,
                title,
                id,
            }) => {
                images.push(dest_url.to_string());
                let safe = sanitize_url(&dest_url);
                Some(Event::Start(Tag::Image {
                    link_type,
                    dest_url: safe.into(),
                    title,
                    id,
                }))
            }
            Event::Start(Tag::Link {
                link_type,
                dest_url,
                title,
                id,
            }) => {
                let safe = sanitize_url(&dest_url);
                Some(Event::Start(Tag::Link {
                    link_type,
                    dest_url: safe.into(),
                    title,
                    id,
                }))
            }
            Event::End(TagEnd::Image) => Some(Event::End(TagEnd::Image)),
            other => Some(other),
        })
        .collect();

    let mut rendered = String::new();
    html::push_html(&mut rendered, events.into_iter());
    (metadata, rendered, images)
}

fn sanitize_url(raw: &str) -> String {
    let trimmed = raw.trim();
    if trimmed.is_empty() || trimmed.starts_with('#') || trimmed.starts_with('/') {
        return trimmed.to_string();
    }
    let low = trimmed.to_lowercase();
    if let Some((scheme, _)) = low.split_once(':') {
        if !matches!(scheme, "http" | "https" | "mailto") && !scheme.contains('/') {
            return String::new();
        }
    }
    trimmed.to_string()
}

fn detect_raster_mime(data: &[u8]) -> Option<&'static str> {
    if data.starts_with(b"\x89PNG\r\n\x1a\n") {
        Some("image/png")
    } else if data.starts_with(b"\xFF\xD8\xFF") {
        Some("image/jpeg")
    } else if data.starts_with(b"GIF87a") || data.starts_with(b"GIF89a") {
        Some("image/gif")
    } else if data.len() >= 12 && &data[0..4] == b"RIFF" && &data[8..12] == b"WEBP" {
        Some("image/webp")
    } else {
        None
    }
}

fn preview_images(root: &Path, skill_rel_dir: &Path, images: &[String]) -> Option<BTreeMap<String, String>> {
    const MAX_IMAGES: usize = 8;
    const MAX_EACH: usize = 2 << 20;
    const MAX_TOTAL: usize = 4 << 20;
    let mut out = BTreeMap::new();
    let mut total = 0usize;
    let base = Url::parse("http://skill.invalid/").ok()?;

    for (i, source) in images.iter().enumerate() {
        if i >= 64 || out.len() >= MAX_IMAGES || total >= MAX_TOTAL {
            break;
        }
        if source.contains(['\\', '?', '#']) {
            continue;
        }
        let Ok(parsed) = base.join(source) else {
            continue;
        };
        if parsed.scheme() != "http" || parsed.host_str() != Some("skill.invalid") || parsed.query().is_some() || parsed.fragment().is_some() {
            continue;
        }
        if source.contains(':') {
            continue;
        }
        if out.contains_key(source) {
            continue;
        }
        let rel = skill_rel_dir.join(Path::new(source));
        let Ok((_, data, truncated)) = open_under_root(root, &rel, MAX_EACH) else {
            continue;
        };
        if truncated || data.len() > MAX_EACH || data.len() > MAX_TOTAL.saturating_sub(total) {
            continue;
        }
        let Some(mime) = detect_raster_mime(&data) else {
            continue;
        };
        total += data.len();
        let encoded = base64::engine::general_purpose::STANDARD.encode(&data);
        out.insert(source.clone(), format!("data:{mime};base64,{encoded}"));
    }
    if out.is_empty() {
        None
    } else {
        Some(out)
    }
}

pub fn read_skill_file(dir: &Path, rel: &Path, seen: &mut HashSet<PathBuf>, render: bool) -> SkillPreview {
    let full = dir.join(rel);
    if !seen.insert(full.clone()) {
        return SkillPreview::default();
    }
    let Ok((resolved, data, truncated)) = open_under_root(dir, rel, MAX_PREVIEW_BYTES) else {
        return SkillPreview::default();
    };
    let content = String::from_utf8_lossy(&data).into_owned();
    let directory = resolved
        .parent()
        .map(|p| p.to_string_lossy().into_owned())
        .unwrap_or_default();
    if !render {
        return SkillPreview {
            directory,
            content,
            truncated,
            ..Default::default()
        };
    }
    let (metadata, rendered, imgs) = render_skill_markdown(&content);
    let rel_dir = rel.parent().unwrap_or_else(|| Path::new(""));
    let images = preview_images(dir, rel_dir, &imgs);
    SkillPreview {
        directory,
        content,
        metadata,
        rendered,
        images,
        by_name: false,
        truncated,
    }
}

impl Tracker {
    pub fn preview(&self, filter: &Filter, skill: &str) -> SkillPreview {
        let Some(home) = user_home_dir() else {
            return SkillPreview::default();
        };
        let homes = self
            .inner
            .read()
            .unwrap_or_else(|e| e.into_inner())
            .homes
            .clone();
        let (plugin, name, scoped) = match skill.split_once(':') {
            Some((p, n)) => (p, n, true),
            None => ("", skill, false),
        };
        if !valid_name_re().is_match(name)
            || name == "."
            || name == ".."
            || name.contains(['/', '\\', ':'])
        {
            return SkillPreview::default();
        }
        let mut seen = HashSet::new();
        for r in self.get_history(filter, skill) {
            let base = homes.get(r.agent.as_str()).cloned().unwrap_or_default();
            let mut roots: Vec<PathBuf> = Vec::new();
            let dir_pb = PathBuf::from(&r.directory);
            if !r.directory.is_empty() && local_path(&dir_pb) {
                for d in [".agents", ".agent", ".claude", ".codex", ".gemini"] {
                    roots.push(dir_pb.join(d).join("skills"));
                }
                roots.push(dir_pb.join("skills"));
            }
            if r.agent == ANTIGRAVITY {
                roots.push(base.join("config").join("skills"));
                for d in GRAVITY_FOLDERS {
                    if *d == "antigravity" {
                        roots.push(base.join(d).join("skills"));
                        roots.push(base.join(d).join("builtin").join("skills"));
                    }
                }
            }
            if scoped
                && local_path(&base)
                && !plugin.is_empty()
                && plugin != "."
                && plugin != ".."
                && !plugin.contains(['/', '\\', ':'])
            {
                let cache = base.join("plugins").join("cache");
                if let Ok(markets) = fs::read_dir(&cache) {
                    for market in markets.flatten() {
                        if !market.file_type().is_ok_and(|t| t.is_dir()) {
                            continue;
                        }
                        let prefix = PathBuf::from(market.file_name()).join(plugin);
                        if let Ok(versions) = fs::read_dir(cache.join(&prefix)) {
                            let mut vers: Vec<_> = versions.flatten().collect();
                            vers.sort_by_key(|v| v.file_name());
                            for v in vers.into_iter().rev() {
                                let rel = prefix.join(v.file_name()).join("skills").join(name).join("SKILL.md");
                                let p = read_skill_file(&cache, &rel, &mut seen, true);
                                if !p.directory.is_empty() {
                                    return p;
                                }
                            }
                        }
                    }
                }
            }
            roots.push(base.join("skills"));
            roots.push(base.join("skills").join(".system"));
            roots.push(home.join(".agents").join("skills"));
            roots.push(home.join(".config").join("magpie").join("library").join("skills"));

            let hint = if !r.file.is_empty() {
                let hp = PathBuf::from(&r.file);
                if hp.is_relative() && !r.directory.is_empty() && local_path(&dir_pb) {
                    dir_pb.join(hp)
                } else {
                    hp
                }
            } else {
                PathBuf::new()
            };

            let mut check_roots = roots.clone();
            check_roots.push(base.join("plugins").join("cache"));
            check_roots.push(base.join("config").join("plugins"));
            if !hint.as_os_str().is_empty() && local_path(&hint) {
                for dir in &check_roots {
                    if !local_path(dir) {
                        continue;
                    }
                    if let Ok(rel) = hint.strip_prefix(dir) {
                        let base_ok = rel
                            .file_name()
                            .and_then(|s| s.to_str())
                            .is_some_and(|s| s.eq_ignore_ascii_case("SKILL.md"));
                        let parent_ok = hint
                            .parent()
                            .and_then(Path::file_name)
                            .and_then(|s| s.to_str())
                            .is_some_and(|s| s.eq_ignore_ascii_case(name));
                        if base_ok && parent_ok {
                            let p = read_skill_file(dir, rel, &mut seen, true);
                            if !p.directory.is_empty() {
                                return p;
                            }
                        }
                    }
                }
            }
            for dir in &roots {
                if !local_path(dir) {
                    continue;
                }
                let mut p = read_skill_file(dir, &PathBuf::from(name).join("SKILL.md"), &mut seen, true);
                if !p.directory.is_empty() {
                    p.by_name = true;
                    return p;
                }
            }
        }
        SkillPreview::default()
    }
}
