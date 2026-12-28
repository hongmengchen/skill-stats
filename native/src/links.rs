use crate::fs_guard::normalize_clean;
use regex::Regex;
use std::path::{Path, PathBuf};
use std::sync::OnceLock;
use url::Url;

fn suite_link_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"\[[^\]\n]*\]\(\s*(?:<([^>]+)>|([^\s)]+))").unwrap())
}

pub fn suite_targets(markdown: &str) -> Vec<PathBuf> {
    let mut links = Vec::new();
    let mut fence = String::new();
    for line in markdown.split('\n') {
        let trim = line.trim();
        if !fence.is_empty() {
            let ch = fence.chars().next().unwrap();
            if trim.starts_with(&fence) && trim.chars().all(|c| c == ch) {
                fence.clear();
            }
            continue;
        }
        if trim.starts_with("~~~") || trim.starts_with("```") {
            let ch = trim.chars().next().unwrap();
            let count = trim.chars().take_while(|&c| c == ch).count();
            fence = ch.to_string().repeat(count);
            continue;
        }
        if line.starts_with("    ") || line.starts_with('\t') {
            continue;
        }
        for cap in suite_link_re().captures_iter(line) {
            let full = cap.get(0).unwrap();
            if full.start() > 0 && line.as_bytes()[full.start() - 1] == b'!' {
                continue;
            }
            if line[..full.start()].bytes().filter(|&b| b == b'`').count() % 2 != 0 {
                continue;
            }
            let raw = cap
                .get(1)
                .or_else(|| cap.get(2))
                .map(|m| m.as_str())
                .unwrap_or("");
            let target_part = raw.split('#').next().unwrap_or("");
            let Ok(unescaped) = Url::parse(&format!("http://x/{target_part}"))
                .map(|u| u.path().trim_start_matches('/').to_string())
            else {
                continue;
            };
            let decoded = percent_decode(target_part).unwrap_or(unescaped);
            if decoded.contains([':', '?', '\0']) {
                continue;
            }
            let pb = normalize_clean(Path::new(&decoded.replace('\\', "/")));
            let is_skill_md = pb
                .file_name()
                .and_then(|s| s.to_str())
                .is_some_and(|s| s.eq_ignore_ascii_case("SKILL.md"));
            if !is_skill_md || pb.is_absolute() || pb == Path::new("SKILL.md") {
                continue;
            }
            if !links.contains(&pb) {
                links.push(pb);
                if links.len() >= 128 {
                    return links;
                }
            }
        }
    }
    links
}

fn percent_decode(s: &str) -> Option<String> {
    let bytes = s.as_bytes();
    let mut out = Vec::with_capacity(bytes.len());
    let mut i = 0;
    while i < bytes.len() {
        if bytes[i] == b'%' {
            if i + 2 >= bytes.len() {
                return None;
            }
            let h = std::str::from_utf8(&bytes[i + 1..i + 3]).ok()?;
            let b = u8::from_str_radix(h, 16).ok()?;
            out.push(b);
            i += 3;
        } else {
            out.push(bytes[i]);
            i += 1;
        }
    }
    String::from_utf8(out).ok()
}
