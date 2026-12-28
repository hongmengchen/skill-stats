use crate::parse::short_title;
use crate::types::{ANTIGRAVITY, CODEX, GRAVITY_FOLDERS};
use rusqlite::{Connection, OpenFlags};
use serde_json::Value;
use std::collections::HashMap;
use std::fs::{self, File};
use std::io::{BufRead, BufReader};
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, Ordering};
use url::Url;

#[derive(Debug, Clone, Default)]
pub struct SessionMeta {
    pub title: String,
    pub cwd: String,
}

pub fn gravity_log(file: &Path, root: &Path) -> bool {
    let Ok(rel) = file.strip_prefix(root) else {
        return false;
    };
    let parts: Vec<String> = rel
        .components()
        .map(|c| c.as_os_str().to_string_lossy().into_owned())
        .collect();
    if parts.len() != 4 || parts[1] != ".system_generated" || parts[2] != "logs" {
        return false;
    }
    match parts[3].as_str() {
        "transcript_full.jsonl" => true,
        "transcript.jsonl" => {
            let full = file.parent().map(|d| d.join("transcript_full.jsonl"));
            match full.and_then(|p| fs::metadata(p).ok()) {
                Some(m) => m.len() == 0,
                None => true,
            }
        }
        _ => false,
    }
}

fn workspace_from_uris(uris: &str) -> String {
    let Ok(paths) = serde_json::from_str::<Vec<String>>(uris) else {
        return String::new();
    };
    for s in paths {
        let Ok(u) = Url::parse(&s) else {
            continue;
        };
        if u.scheme() != "file" || u.host_str().is_some_and(|h| !h.is_empty()) {
            continue;
        }
        if let Ok(pb) = u.to_file_path() {
            if pb.is_absolute() {
                return pb.to_string_lossy().into_owned();
            }
        }
    }
    String::new()
}

fn query_sqlite(
    file: &Path,
    sql: &str,
    index: &mut HashMap<String, SessionMeta>,
    cancel: &AtomicBool,
) -> bool {
    if cancel.load(Ordering::Relaxed) {
        return false;
    }
    let Ok(meta) = fs::metadata(file) else {
        return false;
    };
    if !meta.is_file() {
        return false;
    }
    let flags = OpenFlags::SQLITE_OPEN_READ_ONLY | OpenFlags::SQLITE_OPEN_NO_MUTEX;
    let Ok(conn) = Connection::open_with_flags(file, flags) else {
        return false;
    };
    let _ = conn.execute_batch("PRAGMA query_only = 1; PRAGMA trusted_schema = 0;");
    let Ok(mut stmt) = conn.prepare(sql) else {
        return false;
    };
    let Ok(rows) = stmt.query_map([], |row| {
        let id: String = row.get(0)?;
        let title: Option<String> = row.get(1)?;
        let folder: Option<String> = row.get(2)?;
        Ok((id, title.unwrap_or_default(), folder.unwrap_or_default()))
    }) else {
        return false;
    };
    for row in rows.flatten() {
        if cancel.load(Ordering::Relaxed) {
            return false;
        }
        let (id, title, folder) = row;
        let entry = index.entry(id).or_default();
        if entry.title.is_empty() && !title.is_empty() {
            entry.title = short_title(&title);
        }
        if entry.cwd.is_empty() && !folder.is_empty() {
            entry.cwd = workspace_from_uris(&folder);
        }
    }
    true
}

pub fn session_index(agent: &str, home: &Path, cancel: &AtomicBool) -> HashMap<String, SessionMeta> {
    let mut index = HashMap::new();
    match agent {
        CODEX => {
            let file = home.join("state_5.sqlite");
            if !query_sqlite(
                &file,
                "SELECT id, substr(coalesce(nullif(name,''),title),1,240), NULL FROM threads",
                &mut index,
                cancel,
            ) {
                query_sqlite(
                    &file,
                    "SELECT id, substr(title,1,240), NULL FROM threads",
                    &mut index,
                    cancel,
                );
            }
            if let Ok(f) = File::open(home.join("session_index.jsonl")) {
                let reader = BufReader::new(f);
                for line in reader.lines().map_while(Result::ok) {
                    if cancel.load(Ordering::Relaxed) {
                        break;
                    }
                    if let Ok(v) = serde_json::from_str::<Value>(&line) {
                        let id = v.get("id").and_then(Value::as_str).unwrap_or("");
                        let name = v.get("thread_name").and_then(Value::as_str).unwrap_or("");
                        if !id.is_empty() && !name.is_empty() {
                            index.insert(
                                id.to_string(),
                                SessionMeta {
                                    title: short_title(name),
                                    cwd: String::new(),
                                },
                            );
                        }
                    }
                }
            }
        }
        ANTIGRAVITY => {
            for dir in GRAVITY_FOLDERS {
                let file: PathBuf = home.join(dir).join("conversation_summaries.db");
                query_sqlite(
                    &file,
                    "SELECT conversation_id, substr(title,1,240), workspace_uris FROM conversation_summaries",
                    &mut index,
                    cancel,
                );
            }
        }
        _ => {}
    }
    index
}
