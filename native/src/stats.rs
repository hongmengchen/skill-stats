use crate::config::agent_homes;
use crate::index::{default_index_path, load_log, CachedFile, IndexBatch};
use crate::metadata::{gravity_log, session_index};
use crate::parse::{compressed_log, project_name};
use crate::types::{
    Filter, Rank, ScanReport, Stats, Usage, ANTIGRAVITY, CLAUDE, CODEX, GRAVITY_FOLDERS,
};
use std::collections::{HashMap, HashSet};
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex, RwLock};
use std::thread;
use walkdir::WalkDir;

#[derive(Default)]
pub struct InventoryState {
    pub seq: u64,
    pub dirs: HashMap<String, PathBuf>,
}

pub struct Tracker {
    index_path: Option<PathBuf>,
    index_small: bool,
    pub inventory: Mutex<InventoryState>,
    scan_mu: Mutex<()>,
    cache: Mutex<HashMap<String, CachedFile>>,
    pub inner: RwLock<TrackerData>,
}

#[derive(Default)]
pub struct TrackerData {
    pub records: Vec<Usage>,
    pub homes: HashMap<&'static str, PathBuf>,
}

impl Tracker {
    pub fn new() -> Self {
        let (index_path, index_small) = default_index_path();
        Self {
            index_path,
            index_small,
            inventory: Mutex::new(InventoryState::default()),
            scan_mu: Mutex::new(()),
            cache: Mutex::new(HashMap::new()),
            inner: RwLock::new(TrackerData::default()),
        }
    }

    pub fn scan_with_cancel(
        &self,
        custom_codex: &str,
        custom_claude: &str,
        custom_gemini: &str,
        cancel: &Arc<AtomicBool>,
    ) -> ScanReport {
        let _guard = self.scan_mu.lock().unwrap_or_else(|e| e.into_inner());
        let mut report = ScanReport::default();
        let homes = agent_homes(custom_codex, custom_claude, custom_gemini);
        let prev_cache = self
            .cache
            .lock()
            .unwrap_or_else(|e| e.into_inner())
            .clone();
        let mut next_cache: HashMap<String, CachedFile> = HashMap::with_capacity(prev_cache.len());
        let mut index_opt: Option<Arc<IndexBatch>> = None;
        let mut index_attempted = false;

        let mut records: Vec<Usage> = Vec::new();
        let mut sessions: HashSet<String> = HashSet::new();

        for &agent in &[CODEX, CLAUDE, ANTIGRAVITY] {
            if cancel.load(Ordering::Relaxed) {
                return ScanReport {
                    cancelled: true,
                    ..Default::default()
                };
            }
            let home = homes.get(agent).cloned().unwrap_or_default();
            let meta_index = session_index(agent, &home, cancel);
            let roots: Vec<PathBuf> = match agent {
                CODEX => vec![home.join("sessions"), home.join("archived_sessions")],
                CLAUDE => vec![home.join("projects")],
                ANTIGRAVITY => GRAVITY_FOLDERS
                    .iter()
                    .map(|d| home.join(d).join("brain"))
                    .collect(),
                _ => vec![],
            };

            let mut present = false;
            let mut file_tasks: Vec<(String, PathBuf, bool)> = Vec::new();
            for root in &roots {
                if !root.exists() {
                    continue;
                }
                let walker = WalkDir::new(root).into_iter().filter_entry(|e| {
                    if agent == ANTIGRAVITY && e.file_type().is_dir() && e.path() != root {
                        let Ok(rel) = e.path().strip_prefix(root) else {
                            return false;
                        };
                        let depth = rel.components().count();
                        let name = e.file_name().to_string_lossy();
                        if depth > 3
                            || (depth == 2 && name != ".system_generated")
                            || (depth == 3 && name != "logs")
                        {
                            return false;
                        }
                    }
                    true
                });
                for entry in walker {
                    if cancel.load(Ordering::Relaxed) {
                        return ScanReport {
                            cancelled: true,
                            ..Default::default()
                        };
                    }
                    let Ok(e) = entry else {
                        report.failed += 1;
                        continue;
                    };
                    if e.file_type().is_dir() {
                        present = true;
                        continue;
                    }
                    if !e.file_type().is_file() {
                        continue;
                    }
                    let p = e.path();
                    let is_zst = agent == CODEX && compressed_log(p);
                    let is_jsonl = p
                        .extension()
                        .and_then(|s| s.to_str())
                        .is_some_and(|s| s.eq_ignore_ascii_case("jsonl"));
                    if !is_zst && !is_jsonl {
                        continue;
                    }
                    if agent == ANTIGRAVITY && !gravity_log(p, root) {
                        continue;
                    }
                    let size = e.metadata().map(|m| m.len()).unwrap_or(0);
                    let want_index = is_zst || size >= (128 << 10) || (self.index_small && size > 0);
                    if want_index && !index_attempted {
                        index_attempted = true;
                        if let Some(path) = self.index_path.as_deref() {
                            index_opt = IndexBatch::open(path).map(Arc::new);
                        }
                    }
                    let key = format!("{agent}/{}", p.to_string_lossy());
                    file_tasks.push((key, p.to_path_buf(), want_index));
                }
            }

            let pool_size = thread::available_parallelism()
                .map(|n| n.get().clamp(2, 6))
                .unwrap_or(2);
            let mut results: Vec<(String, CachedFile)> = Vec::with_capacity(file_tasks.len());
            for chunk in file_tasks.chunks(pool_size) {
                if cancel.load(Ordering::Relaxed) {
                    if let Some(idx) = &index_opt {
                        idx.flush();
                    }
                    return ScanReport {
                        cancelled: true,
                        ..Default::default()
                    };
                }
                thread::scope(|s| {
                    let handles: Vec<_> = chunk
                        .iter()
                        .map(|(key, path, want_index)| {
                            let prev = prev_cache.get(key);
                            let idx = if *want_index {
                                index_opt.as_deref()
                            } else {
                                None
                            };
                            let c = cancel.as_ref();
                            s.spawn(move || {
                                (key.clone(), load_log(idx, path, agent, prev, c))
                            })
                        })
                        .collect();
                    for h in handles {
                        if let Ok(pair) = h.join() {
                            results.push(pair);
                        }
                    }
                });
            }

            let mut ordered_keys = Vec::with_capacity(results.len());
            for (k, v) in results {
                ordered_keys.push(k.clone());
                next_cache.insert(k, v);
            }

            for key in &ordered_keys {
                let Some(entry) = next_cache.get(key) else {
                    continue;
                };
                let Some(data) = entry.data.as_ref() else {
                    report.failed += 1;
                    continue;
                };
                if agent == CODEX {
                    if compressed_log(Path::new(key)) {
                        let raw_key = &key[..key.len() - 4];
                        if next_cache
                            .get(raw_key)
                            .and_then(|e| e.data.as_ref())
                            .is_some_and(|d| d.has_valid_row)
                        {
                            continue;
                        }
                    } else if !data.has_valid_row {
                        let packed_key = format!("{key}.zst");
                        if next_cache
                            .get(&packed_key)
                            .and_then(|e| e.data.as_ref())
                            .is_some()
                        {
                            report.skipped += data.skipped;
                            continue;
                        }
                    }
                }
                sessions.insert(format!("{agent}/{}", data.session));
                report.skipped += data.skipped;
                let meta = meta_index.get(&data.session);
                for r in &data.usages {
                    let mut row = r.clone();
                    row.title = meta
                        .map(|m| m.title.clone())
                        .filter(|s| !s.is_empty())
                        .unwrap_or_else(|| data.title.clone());
                    if row.directory.is_empty() {
                        if let Some(cwd) = meta.map(|m| &m.cwd).filter(|s| !s.is_empty()) {
                            row.directory = cwd.clone();
                            row.project = project_name(cwd);
                        }
                    }
                    records.push(row);
                }
            }
            next_cache.retain(|_, v| v.data.is_some());
            if !present {
                report.missing.push(agent.to_string());
            }
        }

        if let Some(idx) = index_opt {
            idx.flush();
        }
        if cancel.load(Ordering::Relaxed) {
            return ScanReport {
                cancelled: true,
                ..Default::default()
            };
        }

        report.sessions = sessions.len();
        records.sort_by(|a, b| a.at.cmp(&b.at));
        let mut seen: HashSet<(String, String, String)> = HashSet::with_capacity(records.len());
        let mut calls: HashSet<(String, String, String)> = HashSet::new();
        let mut unique = Vec::with_capacity(records.len());
        for r in records {
            let key = (r.agent.clone(), r.turn.clone(), r.skill.clone());
            let dup = seen.contains(&key)
                || (!r.evidence.is_empty()
                    && calls.contains(&(r.agent.clone(), r.evidence.clone(), r.skill.clone())));
            if !r.evidence.is_empty() {
                calls.insert((r.agent.clone(), r.evidence.clone(), r.skill.clone()));
            }
            seen.insert(key);
            if !dup {
                unique.push(r);
            }
        }
        unique.shrink_to_fit();

        *self.cache.lock().unwrap_or_else(|e| e.into_inner()) = next_cache;
        let mut inner = self.inner.write().unwrap_or_else(|e| e.into_inner());
        inner.records = unique;
        inner.homes = homes;
        report
    }

    pub fn get_stats(&self, filter: &Filter) -> Stats {
        let inner = self.inner.read().unwrap_or_else(|e| e.into_inner());
        let mut stats = Stats::default();
        let mut by_name: HashMap<String, Rank> = HashMap::new();
        let mut days: HashSet<String> = HashSet::new();
        let mut sessions: HashSet<(String, String, String)> = HashSet::new();

        for r in &inner.records {
            if !filter_matches(filter, r) {
                continue;
            }
            stats.total += 1;
            days.insert(r.local_date());
            let rank = by_name.entry(r.skill.clone()).or_insert_with(|| Rank {
                skill: r.skill.clone(),
                last: r.at,
                ..Default::default()
            });
            rank.count += 1;
            if sessions.insert((r.skill.clone(), r.agent.clone(), r.session.clone())) {
                rank.sessions += 1;
            }
            match r.agent.as_str() {
                CODEX => rank.codex += 1,
                CLAUDE => rank.claude += 1,
                ANTIGRAVITY => rank.antigravity += 1,
                _ => {}
            }
            rank.last = r.at;
        }
        stats.days = days.len();
        let mut ranks: Vec<Rank> = by_name.into_values().collect();
        ranks.sort_by(|a, b| b.count.cmp(&a.count).then_with(|| a.skill.cmp(&b.skill)));
        stats.ranks = ranks;
        stats
    }

    pub fn get_history(&self, filter: &Filter, skill: &str) -> Vec<Usage> {
        let inner = self.inner.read().unwrap_or_else(|e| e.into_inner());
        let mut groups: HashMap<(String, String), usize> = HashMap::new();
        let mut out = Vec::new();
        for r in inner.records.iter().rev() {
            if r.skill == skill && filter_matches(filter, r) {
                let next_id = groups.len() + 1;
                let gid = *groups
                    .entry((r.agent.clone(), r.session.clone()))
                    .or_insert(next_id);
                let mut row = r.clone();
                row.session_group = gid;
                out.push(row);
            }
        }
        out
    }
}

pub fn filter_matches(f: &Filter, r: &Usage) -> bool {
    if !f.project.is_empty() {
        if r.directory.is_empty() {
            return false;
        }
        let a = Path::new(&f.project).to_string_lossy().replace('\\', "/");
        let b = Path::new(&r.directory).to_string_lossy().replace('\\', "/");
        let a = a.trim_end_matches('/');
        let b = b.trim_end_matches('/');
        #[cfg(windows)]
        if !a.eq_ignore_ascii_case(b) {
            return false;
        }
        #[cfg(not(windows))]
        if a != b {
            return false;
        }
    }
    if !f.agent.is_empty() && f.agent != r.agent {
        return false;
    }
    if f.start.is_empty() && f.end.is_empty() {
        return true;
    }
    let day = r.local_date();
    day >= f.start && (f.end.is_empty() || day <= f.end)
}
