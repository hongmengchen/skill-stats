use crate::fs_guard::{is_linked, same_file_identity};
use crate::types::{FileDiff, Installation, Issue};
use sha2::{Digest, Sha256};
use std::collections::BTreeMap;
use std::fs::{self, File};
use std::io::Read;
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, Ordering};

pub const SKILLS_COMPUTED_SHA: &str = "skills-computed-sha256";
pub const MAGPIE_SHA: &str = "magpie-sha256";
const DIGEST_MAX_ENTRIES: usize = 2048;
const DIGEST_MAX_BYTES: u64 = 32 << 20;
const DIGEST_MAX_DEPTH: usize = 32;

fn issue_cancelled() -> Issue {
    Issue { code: "cancelled".into(), message: "已取消目录核验。".into() }
}
fn issue_limit() -> Issue {
    Issue { code: "digest-limit".into(), message: "目录超过核验上限（2048 项、32 MiB 或 32 层），无法完整比较。".into() }
}
fn issue_read() -> Issue {
    Issue { code: "digest-read".into(), message: "无法完整读取目录，请检查文件是否变动及读取权限。".into() }
}
fn issue_link() -> Issue {
    Issue { code: "digest-link".into(), message: "目录中存在链接或特殊文件，已停止核验，未读取链接目标。".into() }
}

struct FolderDigest {
    files: BTreeMap<String, [u8; 32]>,
    hash: String,
}

pub fn compare_folders(left: &Path, right: &Path, cancel: &AtomicBool) -> FileDiff {
    let a = match digest_folder(left, "", cancel) {
        Ok(d) => d,
        Err(i) => return FileDiff { issues: vec![i], ..Default::default() },
    };
    let b = match digest_folder(right, "", cancel) {
        Ok(d) => d,
        Err(i) => return FileDiff { issues: vec![i], ..Default::default() },
    };
    let mut diff = FileDiff::default();
    for (name, sum) in &b.files {
        match a.files.get(name) {
            None => diff.added.push(name.clone()),
            Some(old) if old != sum => diff.changed.push(name.clone()),
            Some(_) => {}
        }
    }
    for name in a.files.keys() {
        if !b.files.contains_key(name) {
            diff.missing.push(name.clone());
        }
    }
    diff
}

pub fn check_baseline(item: &Installation, cancel: &AtomicBool) -> (String, Vec<Issue>) {
    const UNKNOWN: &str = "未核验";
    for issue in &item.issues {
        if issue.code == "pending" || issue.code == "missing" {
            return (UNKNOWN.into(), vec![]);
        }
    }
    let mut algorithm = "";
    let mut expected = "";
    for source in &item.sources {
        if source.algorithm != SKILLS_COMPUTED_SHA && source.algorithm != MAGPIE_SHA {
            continue;
        }
        if source.hash.len() != 64 || hex::decode(&source.hash).is_err() {
            continue;
        }
        if !algorithm.is_empty() && (algorithm != source.algorithm || !expected.eq_ignore_ascii_case(&source.hash)) {
            return (
                UNKNOWN.into(),
                vec![Issue {
                    code: "baseline-conflict".into(),
                    message: "存在多份不同的安装基线，无法确定应使用哪一份。".into(),
                }],
            );
        }
        algorithm = &source.algorithm;
        expected = &source.hash;
    }
    if algorithm.is_empty() {
        return (UNKNOWN.into(), vec![]);
    }
    let current = match digest_folder(Path::new(&item.directory), algorithm, cancel) {
        Ok(d) => d,
        Err(issue) => return (UNKNOWN.into(), vec![issue]),
    };
    if current.hash.eq_ignore_ascii_case(expected) {
        return ("与安装基线一致".into(), vec![]);
    }
    if !item.original.is_empty() && !item.name.is_empty() && item.original != item.name {
        return (
            UNKNOWN.into(),
            vec![Issue {
                code: "baseline-alias".into(),
                message: "安装名与原名不同，无法排除改名对摘要的影响。".into(),
            }],
        );
    }
    (
        "与安装基线不同".into(),
        vec![Issue {
            code: "baseline-different".into(),
            message: "与安装基线不同，请对照配套文件和 SKILL.md。".into(),
        }],
    )
}

fn skip_entry(algorithm: &str, name: &str, is_dir: bool) -> bool {
    match algorithm {
        SKILLS_COMPUTED_SHA => {
            name == "metadata.json"
                || (is_dir && matches!(name, ".git" | "__pycache__" | "__pypackages__"))
        }
        MAGPIE_SHA => {
            name == ".git"
                || name == ".magpie-library"
                || name.eq_ignore_ascii_case(".DS_Store")
                || name.eq_ignore_ascii_case("desktop.ini")
                || name.eq_ignore_ascii_case("Thumbs.db")
        }
        _ => name == ".git",
    }
}

fn digest_folder(dir: &Path, algorithm: &str, cancel: &AtomicBool) -> Result<FolderDigest, Issue> {
    if cancel.load(Ordering::Relaxed) {
        return Err(issue_cancelled());
    }
    let meta = fs::symlink_metadata(dir).map_err(|_| issue_read())?;
    if is_linked(dir, &meta) || !meta.is_dir() {
        return Err(issue_link());
    }
    let mut files: Vec<(String, PathBuf, fs::Metadata)> = Vec::new();
    let mut remaining = DIGEST_MAX_ENTRIES as isize;
    let mut total_bytes: u64 = 0;

    fn walk(
        dir: &Path,
        rel: &str,
        algorithm: &str,
        depth: usize,
        remaining: &mut isize,
        total_bytes: &mut u64,
        files: &mut Vec<(String, PathBuf, fs::Metadata)>,
        cancel: &AtomicBool,
    ) -> Result<(), Issue> {
        if depth > DIGEST_MAX_DEPTH {
            return Err(issue_limit());
        }
        let rd = fs::read_dir(dir).map_err(|_| issue_read())?;
        let mut names = Vec::new();
        for entry in rd {
            let e = entry.map_err(|_| issue_read())?;
            let name = e
                .file_name()
                .into_string()
                .map_err(|_| issue_read())?;
            names.push(name);
            *remaining -= 1;
            if *remaining < 0 {
                return Err(issue_limit());
            }
        }
        names.sort();
        for name in names {
            if cancel.load(Ordering::Relaxed) {
                return Err(issue_cancelled());
            }
            if name.contains(['\\', ':']) {
                return Err(issue_read());
            }
            let full = dir.join(&name);
            let fi = fs::symlink_metadata(&full).map_err(|_| issue_read())?;
            if skip_entry(algorithm, &name, fi.is_dir()) {
                continue;
            }
            let rel_path = if rel.is_empty() {
                name.clone()
            } else {
                format!("{rel}/{name}")
            };
            if is_linked(&full, &fi) {
                return Err(issue_link());
            } else if fi.is_dir() {
                walk(&full, &rel_path, algorithm, depth + 1, remaining, total_bytes, files, cancel)?;
            } else if fi.is_file() {
                let sz = fi.len();
                if sz > DIGEST_MAX_BYTES.saturating_sub(*total_bytes) {
                    return Err(issue_limit());
                }
                *total_bytes += sz;
                files.push((rel_path, full, fi));
            } else {
                return Err(issue_link());
            }
        }
        Ok(())
    }

    walk(dir, "", algorithm, 0, &mut remaining, &mut total_bytes, &mut files, cancel)?;
    if algorithm == SKILLS_COMPUTED_SHA {
        files.sort_by(|a, b| a.0.cmp(&b.0));
    }

    let mut out_files = BTreeMap::new();
    let mut hasher = Sha256::new();

    for (rel_path, full, expected_meta) in files {
        if cancel.load(Ordering::Relaxed) {
            return Err(issue_cancelled());
        }
        let f = File::open(&full).map_err(|_| issue_read())?;
        let now_meta = f.metadata().map_err(|_| issue_read())?;
        if !now_meta.is_file()
            || now_meta.len() != expected_meta.len()
            || now_meta.modified().ok() != expected_meta.modified().ok()
        {
            return Err(issue_read());
        }
        let mut data = Vec::with_capacity(expected_meta.len() as usize);
        (&f).take(DIGEST_MAX_BYTES + 1)
            .read_to_end(&mut data)
            .map_err(|_| issue_read())?;
        if data.len() as u64 != expected_meta.len() || !same_file_identity(&f, &now_meta, &full) {
            return Err(issue_read());
        }
        match algorithm {
            SKILLS_COMPUTED_SHA => {
                let normalized = if !data.contains(&0) && data.windows(2).any(|w| w == b"\r\n") {
                    let mut out = Vec::with_capacity(data.len());
                    let mut i = 0;
                    while i < data.len() {
                        if i + 1 < data.len() && data[i] == b'\r' && data[i + 1] == b'\n' {
                            out.push(b'\n');
                            i += 2;
                        } else {
                            out.push(data[i]);
                            i += 1;
                        }
                    }
                    out
                } else {
                    data
                };
                hasher.update(format!("{rel_path}\0{}\0", normalized.len()).as_bytes());
                hasher.update(&normalized);
            }
            MAGPIE_SHA => {
                hasher.update(format!("file {rel_path} {}\n", data.len()).as_bytes());
                hasher.update(&data);
            }
            _ => {
                let sum: [u8; 32] = Sha256::digest(&data).into();
                out_files.insert(rel_path, sum);
            }
        }
    }
    if cancel.load(Ordering::Relaxed) {
        return Err(issue_cancelled());
    }
    Ok(FolderDigest {
        files: out_files,
        hash: if algorithm.is_empty() {
            String::new()
        } else {
            hex::encode(hasher.finalize())
        },
    })
}
