use crate::config::profile_file;
use crate::fs_guard::{file_revision, same_file_identity, user_cache_dir};
use crate::parse::{compressed_log, parse_stream, Transcript};
use crate::types::{FileRevision, Usage, CODEX};
use chrono::{DateTime, FixedOffset};
use rusqlite::{params, Connection};
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use std::fs::{self, File};
use std::io::{self, Read, Seek, SeekFrom};
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Mutex;
use std::time::{SystemTime, UNIX_EPOCH};

const SCAN_FORMAT: i32 = 2;
const MAX_CACHED_BYTES: usize = 8 << 20;

#[derive(Debug, Clone, Serialize, Deserialize)]
struct IndexedUsage {
    skill: String,
    project: String,
    source: String,
    file: String,
    directory: String,
    session: String,
    turn: String,
    evidence: String,
    at: DateTime<FixedOffset>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
struct IndexedLog {
    format: i32,
    revision: FileRevision,
    session: String,
    title: String,
    skipped: usize,
    has_valid_row: bool,
    rows: Vec<IndexedUsage>,
}

#[derive(Debug, Clone)]
pub struct CachedFile {
    pub revision: FileRevision,
    pub data: Option<Transcript>,
}

pub fn default_index_path() -> (Option<PathBuf>, bool) {
    if std::env::var_os("HMCK_DISABLE_STATS_INDEX").as_deref() == Some("1".as_ref()) {
        return (None, false);
    }
    if std::env::var_os("HMCK_V2_ROOT")
        .filter(|s| !s.is_empty())
        .is_some()
    {
        return (profile_file("scan-v2.sqlite").ok(), true);
    }
    let path = user_cache_dir().map(|r| r.join("hmck").join("skill-stats").join("scan-v1.sqlite"));
    (path, false)
}

pub struct IndexBatch {
    conn: Mutex<Connection>,
    pending: Mutex<Vec<([u8; 32], Vec<u8>, Vec<u8>)>>,
}

impl IndexBatch {
    pub fn open(file: &Path) -> Option<Self> {
        if let Some(parent) = file.parent() {
            fs::create_dir_all(parent).ok()?;
        }
        let conn = Connection::open(file).ok()?;
        conn.execute_batch(
            "CREATE TABLE IF NOT EXISTS scans (
                key BLOB PRIMARY KEY,
                digest BLOB NOT NULL,
                parsed BLOB NOT NULL,
                updated INTEGER NOT NULL
            ) WITHOUT ROWID;",
        )
        .ok()?;
        let cutoff = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap_or_default()
            .as_secs() as i64
            - 30 * 86400;
        let _ = conn.execute("DELETE FROM scans WHERE updated < ?1", params![cutoff]);
        Some(Self {
            conn: Mutex::new(conn),
            pending: Mutex::new(Vec::new()),
        })
    }

    pub fn read(&self, key: &[u8; 32], rev: FileRevision, digest: Option<&[u8]>, agent: &str) -> Option<Transcript> {
        let conn = self.conn.lock().ok()?;
        let raw: Vec<u8> = if rev == FileRevision::default() {
            let d = digest?;
            conn.query_row(
                "SELECT parsed FROM scans WHERE key=?1 AND length(parsed)<=?2 AND digest=?3",
                params![key.as_slice(), MAX_CACHED_BYTES as i64, d],
                |r| r.get(0),
            )
            .ok()?
        } else {
            conn.query_row(
                "SELECT parsed FROM scans WHERE key=?1 AND length(parsed)<=?2",
                params![key.as_slice(), MAX_CACHED_BYTES as i64],
                |r| r.get(0),
            )
            .ok()?
        };
        let entry: IndexedLog = serde_json::from_slice(&raw).ok()?;
        if entry.format != SCAN_FORMAT || entry.revision != rev {
            return None;
        }
        let usages = entry
            .rows
            .into_iter()
            .map(|r| Usage {
                skill: r.skill,
                agent: agent.to_string(),
                project: r.project,
                source: r.source,
                title: String::new(),
                session_group: 0,
                file: r.file,
                directory: r.directory,
                session: r.session,
                turn: r.turn,
                evidence: r.evidence,
                at: r.at,
            })
            .collect();
        Some(Transcript {
            session: entry.session,
            title: entry.title,
            skipped: entry.skipped,
            has_valid_row: entry.has_valid_row,
            usages,
            ..Default::default()
        })
    }

    pub fn add(&self, key: [u8; 32], digest: Vec<u8>, parsed: Vec<u8>) {
        if let Ok(mut pending) = self.pending.lock() {
            pending.push((key, digest, parsed));
            if pending.len() >= 100 {
                drop(pending);
                self.flush();
            }
        }
    }

    pub fn flush(&self) {
        let rows = {
            let Ok(mut pending) = self.pending.lock() else {
                return;
            };
            if pending.is_empty() {
                return;
            }
            std::mem::take(&mut *pending)
        };
        let Ok(mut conn) = self.conn.lock() else {
            return;
        };
        let Ok(tx) = conn.transaction() else {
            return;
        };
        let now = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap_or_default()
            .as_secs() as i64;
        for (key, digest, parsed) in rows {
            if tx
                .execute(
                    "INSERT OR REPLACE INTO scans(key,digest,parsed,updated) VALUES (?1,?2,?3,?4)",
                    params![key.as_slice(), digest, parsed, now],
                )
                .is_err()
            {
                return;
            }
        }
        let _ = tx.commit();
    }
}

struct HashReader<'a, R> {
    inner: R,
    hasher: Option<&'a mut Sha256>,
    cancel: &'a AtomicBool,
}

impl<'a, R: Read> Read for HashReader<'a, R> {
    fn read(&mut self, buf: &mut [u8]) -> io::Result<usize> {
        if self.cancel.load(Ordering::Relaxed) {
            return Err(io::Error::new(io::ErrorKind::Interrupted, "cancelled"));
        }
        let n = self.inner.read(buf)?;
        if n > 0 {
            if let Some(h) = self.hasher.as_mut() {
                h.update(&buf[..n]);
            }
        }
        Ok(n)
    }
}

pub fn load_log(
    index: Option<&IndexBatch>,
    file: &Path,
    agent: &str,
    previous: Option<&CachedFile>,
    cancel: &AtomicBool,
) -> CachedFile {
    if cancel.load(Ordering::Relaxed) {
        return CachedFile {
            revision: FileRevision::default(),
            data: None,
        };
    }
    let Ok(mut f) = File::open(file) else {
        return CachedFile {
            revision: FileRevision::default(),
            data: None,
        };
    };
    let Ok(before) = f.metadata() else {
        return CachedFile {
            revision: FileRevision::default(),
            data: None,
        };
    };
    if !before.is_file() {
        return CachedFile {
            revision: FileRevision::default(),
            data: None,
        };
    }
    let rev = file_revision(&f, &before);
    let mut key = [0u8; 32];
    let mut data: Option<Transcript> = None;

    if let Some(prev) = previous {
        if rev != FileRevision::default() && prev.revision == rev && prev.data.is_some() {
            data = prev.data.clone();
        }
    }
    if data.is_none() {
        if let Some(idx) = index {
            let mut h = Sha256::new();
            h.update(format!("{agent}/{}", file.to_string_lossy()).as_bytes());
            key.copy_from_slice(&h.finalize());
            let mut fallback_digest = None;
            if rev == FileRevision::default() {
                let mut fh = Sha256::new();
                let mut reader = HashReader {
                    inner: &mut f,
                    hasher: Some(&mut fh),
                    cancel,
                };
                if io::copy(&mut reader, &mut io::sink()).is_err() {
                    return CachedFile {
                        revision: rev,
                        data: None,
                    };
                }
                if f.seek(SeekFrom::Start(0)).is_err() {
                    return CachedFile {
                        revision: rev,
                        data: None,
                    };
                }
                fallback_digest = Some(fh.finalize().to_vec());
            }
            data = idx.read(&key, rev, fallback_digest.as_deref(), agent);
        }
    }

    let hit = data.is_some();
    let mut digest_out = Vec::new();
    if !hit {
        let mut fh = Sha256::new();
        let is_zst = agent == CODEX && compressed_log(file);
        if is_zst && before.len() == 0 {
            return CachedFile {
                revision: rev,
                data: None,
            };
        }
        let logical = if is_zst {
            let s = file.to_string_lossy();
            PathBuf::from(&s[..s.len() - 4])
        } else {
            file.to_path_buf()
        };
        let parsed = {
            let hr = HashReader {
                inner: &mut f,
                hasher: index.map(|_| &mut fh),
                cancel,
            };
            if is_zst {
                match zstd::stream::read::Decoder::new(hr) {
                    Ok(dec) => parse_stream(dec, agent, &logical),
                    Err(e) => Err(e),
                }
            } else {
                parse_stream(hr, agent, &logical)
            }
        };
        match parsed {
            Ok(t) => data = Some(t),
            Err(_) => {
                return CachedFile {
                    revision: rev,
                    data: None,
                };
            }
        }
        if index.is_some() {
            digest_out = fh.finalize().to_vec();
        }
    }

    if cancel.load(Ordering::Relaxed) || !same_file_identity(&f, &before, file) {
        return CachedFile {
            revision: rev,
            data: None,
        };
    }

    if !hit {
        if let (Some(idx), Some(t)) = (index, data.as_ref()) {
            let payload = IndexedLog {
                format: SCAN_FORMAT,
                revision: rev,
                session: t.session.clone(),
                title: t.title.clone(),
                skipped: t.skipped,
                has_valid_row: t.has_valid_row,
                rows: t
                    .usages
                    .iter()
                    .map(|r| IndexedUsage {
                        skill: r.skill.clone(),
                        project: r.project.clone(),
                        source: r.source.clone(),
                        file: r.file.clone(),
                        directory: r.directory.clone(),
                        session: r.session.clone(),
                        turn: r.turn.clone(),
                        evidence: r.evidence.clone(),
                        at: r.at,
                    })
                    .collect(),
            };
            if let Ok(raw) = serde_json::to_vec(&payload) {
                if raw.len() <= MAX_CACHED_BYTES {
                    idx.add(key, digest_out, raw);
                }
            }
        }
    }

    CachedFile { revision: rev, data }
}
