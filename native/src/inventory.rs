use crate::config::{agent_homes, load_settings};
use crate::diff::{check_baseline, compare_folders};
use crate::fs_guard::{
    check_directory, expand_base, is_linked, link_kind, local_path, normalize_clean, path_key,
    plain_dir, short_id, user_home_dir, DirCheckError,
};
use crate::links::suite_targets;
use crate::parse::valid_name_re;
use crate::preview::read_skill_file;
use crate::sources::{normalize_repo, read_records, InstallRecord};
use crate::stats::Tracker;
use crate::types::{
    Entrance, Evidence, FileDiff, Installation, InventoryReport, Issue, Preferences, SkillPreview,
    Usage, ANTIGRAVITY, CLAUDE, CODEX, GRAVITY_FOLDERS,
};
use std::collections::{BTreeMap, HashMap, HashSet};
use std::fs::{self, File};
use std::io::{BufRead, BufReader, Read};
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Arc;

#[derive(Clone)]
struct Location {
    path: PathBuf,
    agent: String,
    scope: String,
    project: String,
    repo: String,
}

struct Scanner {
    report: InventoryReport,
    roots: Vec<Location>,
    dirs: HashMap<String, Installation>,
    paths: HashMap<String, String>, // path_key -> dir_key
    records: BTreeMap<String, Vec<InstallRecord>>,
    checkouts: HashMap<String, Evidence>,
    seen_roots: HashSet<String>,
    budget: isize,
}

impl Scanner {
    fn new() -> Self {
        Self {
            report: InventoryReport::default(),
            roots: Vec::new(),
            dirs: HashMap::new(),
            paths: HashMap::new(),
            records: BTreeMap::new(),
            checkouts: HashMap::new(),
            seen_roots: HashSet::new(),
            budget: 20_000,
        }
    }

    fn warn(&mut self, code: &str, msg: &str) {
        let issue = Issue {
            code: code.into(),
            message: msg.into(),
        };
        if !self.report.diagnostics.contains(&issue) {
            self.report.diagnostics.push(issue);
        }
    }

    fn report_dir(&mut self, err: DirCheckError, required: bool) {
        match err {
            DirCheckError::NotFound => {
                if required {
                    self.warn("missing_root", "所选扫描目录不存在，请检查设置。");
                }
            }
            DirCheckError::Permission => self.warn("permission", "部分目录权限不足，已跳过。"),
            DirCheckError::Linked(_) => self.warn("linked_root", "扫描根目录包含链接，请选择真实目录核验。"),
            DirCheckError::Invalid => self.warn("invalid_root", "部分目录无法读取，请使用本机绝对路径。"),
        }
    }

    fn add_root(&mut self, r: Location) {
        let key = format!("{}\0{}\0{}", path_key(&r.path), r.agent, r.scope);
        if self.seen_roots.insert(key) {
            self.roots.push(r);
        }
    }

    fn load(&mut self, root: &Path, rel: &str, kind: &str, scope: &str) {
        if let Err(e) = check_directory(root) {
            self.report_dir(e, false);
            return;
        }
        let (recs, issues) = read_records(root, rel, kind);
        for v in issues {
            self.warn(&v.code, &v.message);
        }
        self.records.entry(scope.to_string()).or_default().extend(recs);
    }

    fn children(&mut self, dir: &Path, cancel: &AtomicBool) -> Vec<(String, PathBuf, fs::Metadata)> {
        if cancel.load(Ordering::Relaxed) {
            return vec![];
        }
        if self.budget <= 0 {
            self.warn("limit", "目录项达到上限，请缩小范围。");
            return vec![];
        }
        let Ok(rd) = fs::read_dir(dir) else {
            self.report_dir(DirCheckError::Permission, false);
            return vec![];
        };
        let mut out = Vec::new();
        for entry in rd {
            if self.budget <= 0 {
                self.warn("limit", "目录项达到上限，请缩小范围。");
                break;
            }
            let Ok(e) = entry else {
                self.report_dir(DirCheckError::Permission, false);
                continue;
            };
            let name = e.file_name().to_string_lossy().into_owned();
            let path = e.path();
            let Ok(meta) = fs::symlink_metadata(&path) else {
                continue;
            };
            self.budget -= 1;
            out.push((name, path, meta));
        }
        out.sort_by(|a, b| a.0.cmp(&b.0));
        out
    }

    fn plugin_roots(&mut self, dir: &Path, agent: &str, depth: usize, cancel: &AtomicBool) {
        if depth == 0 || cancel.load(Ordering::Relaxed) {
            return;
        }
        if let Err(e) = check_directory(dir) {
            self.report_dir(e, false);
            return;
        }
        for (name, child, meta) in self.children(dir, cancel) {
            if !meta.is_dir() || is_linked(&child, &meta) || name.starts_with('.') {
                continue;
            }
            if name == "skills" {
                self.add_root(Location {
                    path: child,
                    agent: agent.into(),
                    scope: "global".into(),
                    project: String::new(),
                    repo: String::new(),
                });
            } else {
                self.plugin_roots(&child, agent, depth - 1, cancel);
            }
        }
    }

    fn configure(&mut self, p: &Preferences, cancel: &AtomicBool) {
        let Some(home_raw) = user_home_dir() else {
            self.warn("home", "无法定位本机用户目录。");
            return;
        };
        if !local_path(&home_raw) {
            self.warn("home", "无法定位本机用户目录。");
            return;
        }
        let home = expand_base(&home_raw);
        let shared = home.join(".agents");
        self.add_root(Location {
            path: shared.join("skills"),
            agent: "共享".into(),
            scope: "global".into(),
            project: String::new(),
            repo: String::new(),
        });
        self.add_root(Location {
            path: home.join(".cursor").join("skills"),
            agent: "Cursor".into(),
            scope: "global".into(),
            project: String::new(),
            repo: String::new(),
        });
        self.load(&shared, ".skill-lock.json", "global", "global");
        if let Some(x) = std::env::var_os("XDG_STATE_HOME").filter(|s| !s.is_empty()) {
            self.load(&PathBuf::from(x).join("skills"), ".skill-lock.json", "global", "global");
        }

        let mag = if !p.magpie.is_empty() {
            PathBuf::from(&p.magpie)
        } else {
            let cfg = std::env::var_os("XDG_CONFIG_HOME")
                .filter(|s| !s.is_empty())
                .map(PathBuf::from)
                .unwrap_or_else(|| home.join(".config"));
            cfg.join("magpie")
        };
        let mag = expand_base(&mag);
        match check_directory(&mag) {
            Err(e) => self.report_dir(e, !p.magpie.is_empty()),
            Ok(_) => {
                self.load(&mag, "library.json", "magpie", "magpie");
                self.add_root(Location {
                    path: mag.join("library").join("skills"),
                    agent: String::new(),
                    scope: "library".into(),
                    project: String::new(),
                    repo: String::new(),
                });
            }
        }

        let homes = agent_homes(&p.codex, &p.claude, &p.antigravity);
        for &agent in &[CODEX, CLAUDE, ANTIGRAVITY] {
            let base = expand_base(homes.get(agent).unwrap());
            if let Err(e) = check_directory(&base) {
                self.report_dir(e, false);
                continue;
            }
            for rel in ["skills", "skills/.system"] {
                self.add_root(Location {
                    path: base.join(rel),
                    agent: agent.into(),
                    scope: "global".into(),
                    project: String::new(),
                    repo: String::new(),
                });
            }
            if agent == ANTIGRAVITY {
                self.add_root(Location {
                    path: base.join("config").join("skills"),
                    agent: agent.into(),
                    scope: "global".into(),
                    project: String::new(),
                    repo: String::new(),
                });
                for d in GRAVITY_FOLDERS {
                    self.add_root(Location {
                        path: base.join(d).join("skills"),
                        agent: agent.into(),
                        scope: "global".into(),
                        project: String::new(),
                        repo: String::new(),
                    });
                    self.add_root(Location {
                        path: base.join(d).join("builtin").join("skills"),
                        agent: agent.into(),
                        scope: "global".into(),
                        project: String::new(),
                        repo: String::new(),
                    });
                }
                self.plugin_roots(&base.join("config").join("plugins"), agent, 4, cancel);
            }
            self.plugin_roots(&base.join("plugins").join("cache"), agent, 4, cancel);
        }

        for (text, scope) in [(&p.repositories, "library"), (&p.projects, "project")] {
            for line in text.split('\n') {
                let raw = line.trim();
                if raw.is_empty() {
                    continue;
                }
                if self.roots.len() > 1024 || cancel.load(Ordering::Relaxed) {
                    self.warn("limit", "扫描位置过多，请缩小目录范围。");
                    return;
                }
                let root = expand_base(&normalize_clean(Path::new(raw)));
                if !local_path(&root) || root.parent() == Some(&root) {
                    self.report_dir(DirCheckError::Invalid, true);
                    continue;
                }
                if let Err(e) = check_directory(&root) {
                    self.report_dir(e, true);
                    continue;
                }
                let repo = repository_origin(&root);
                let pk = path_key(&root);
                if !self.records.contains_key(&pk) {
                    self.load(&root, "skills-lock.json", "project", &pk);
                }
                if scope == "project" {
                    for (dir, agent) in [
                        (".agents", "共享"),
                        (".agent", "共享"),
                        (".codex", CODEX),
                        (".claude", CLAUDE),
                        (".gemini", ANTIGRAVITY),
                        (".antigravity", ANTIGRAVITY),
                    ] {
                        self.add_root(Location {
                            path: root.join(dir).join("skills"),
                            agent: agent.into(),
                            scope: "project".into(),
                            project: root.to_string_lossy().into_owned(),
                            repo: String::new(),
                        });
                    }
                }
                self.add_root(Location {
                    path: root.join("skills"),
                    agent: String::new(),
                    scope: scope.into(),
                    project: root.to_string_lossy().into_owned(),
                    repo: repo.clone(),
                });
                if scope == "library" {
                    self.add_root(Location {
                        path: root.join(".agents").join("skills"),
                        agent: "共享".into(),
                        scope: "project".into(),
                        project: root.to_string_lossy().into_owned(),
                        repo: repo.clone(),
                    });
                    self.add_root(Location {
                        path: root.clone(),
                        agent: String::new(),
                        scope: "library".into(),
                        project: root.to_string_lossy().into_owned(),
                        repo,
                    });
                }
            }
        }
    }

    fn trusted(&self, p: &Path) -> bool {
        if !local_path(p) {
            return false;
        }
        let pk = normalize_clean(p);
        self.roots.iter().any(|r| {
            let rp = normalize_clean(&r.path);
            if let Ok(rel) = pk.strip_prefix(&rp) {
                !rel.as_os_str().is_empty()
            } else {
                #[cfg(windows)]
                {
                    let a = path_key(&pk);
                    let b = path_key(&rp);
                    a.len() > b.len()
                        && a.starts_with(&b)
                        && (a.as_bytes().get(b.len()) == Some(&b'\\')
                            || a.as_bytes().get(b.len()) == Some(&b'/'))
                }
                #[cfg(not(windows))]
                false
            }
        })
    }

    fn resolve(&self, start: &Path) -> (PathBuf, Option<Issue>) {
        let mut cur = start.to_path_buf();
        let mut seen = HashSet::new();
        for _ in 0..24 {
            if !self.trusted(&cur) {
                return (
                    cur,
                    Some(Issue {
                        code: "outside".into(),
                        message: "链接越出扫描范围，未读取内容。请添加可信技能目录后重试。".into(),
                    }),
                );
            }
            let key = path_key(&cur);
            if !seen.insert(key) {
                break;
            }
            match check_directory(&cur) {
                Ok(_) => return (cur, None),
                Err(DirCheckError::Permission) => {
                    return (
                        cur,
                        Some(Issue {
                            code: "permission".into(),
                            message: "目录权限不足，请检查访问权限。".into(),
                        }),
                    )
                }
                Err(DirCheckError::Linked(part)) => {
                    let Ok(target) = fs::read_link(&part) else {
                        return (
                            cur,
                            Some(Issue {
                                code: "broken".into(),
                                message: "无法读取链接，请核对入口。".into(),
                            }),
                        );
                    };
                    let mut to = if target.is_absolute() {
                        target
                    } else {
                        let ts = target.to_string_lossy().replace('\\', "/");
                        if ts.starts_with('/') {
                            return (
                                cur,
                                Some(Issue {
                                    code: "outside".into(),
                                    message: "链接目标未核验。".into(),
                                }),
                            );
                        }
                        part.parent().unwrap_or_else(|| Path::new("")).join(target)
                    };
                    if let Ok(suffix) = cur.strip_prefix(&part) {
                        if !suffix.as_os_str().is_empty() {
                            to = to.join(suffix);
                        }
                    }
                    cur = normalize_clean(&to);
                }
                Err(_) => {
                    return (
                        cur,
                        Some(Issue {
                            code: "broken".into(),
                            message: "入口不可用，请核对链接目标。".into(),
                        }),
                    )
                }
            }
        }
        (
            cur,
            Some(Issue {
                code: "loop".into(),
                message: "检测到链接环或过长的链接链，请检查入口。".into(),
            }),
        )
    }

    fn ensure_instance(&mut self, dir: &Path, name: &str) -> String {
        let key = path_key(dir);
        self.dirs.entry(key.clone()).or_insert_with(|| Installation {
            id: short_id(&key),
            name: name.to_string(),
            original: name.to_string(),
            directory: dir.to_string_lossy().into_owned(),
            baseline: "未核验".into(),
            ..Default::default()
        });
        key
    }

    fn register(&mut self, dir_key: &str, loc: &Location, path: &Path, link: &str) {
        self.paths.insert(path_key(path), dir_key.to_string());
        let Some(it) = self.dirs.get_mut(dir_key) else {
            return;
        };
        if it.scope.is_empty() || (it.scope == "library" && !loc.agent.is_empty()) {
            it.scope = loc.scope.clone();
            it.project = loc.project.clone();
        }
        if !loc.agent.is_empty() {
            let entry = Entrance {
                agent: loc.agent.clone(),
                path: path.to_string_lossy().into_owned(),
                project: loc.project.clone(),
                scope: loc.scope.clone(),
                link: link.to_string(),
            };
            if !it.entries.iter().any(|x| {
                x.agent == entry.agent
                    && path_key(Path::new(&x.path)) == path_key(path)
                    && x.scope == entry.scope
            }) {
                it.entries.push(entry);
            }
        }
        if !loc.repo.is_empty() && it.present && path_key(path) == path_key(Path::new(&it.directory)) {
            let rel = path
                .strip_prefix(Path::new(&loc.project))
                .map(|r| r.to_string_lossy().replace('\\', "/"))
                .unwrap_or_default();
            self.checkouts.insert(
                dir_key.to_string(),
                Evidence {
                    repo: loc.repo.clone(),
                    path: rel,
                    origin: ".git/config".into(),
                    kind: "git".into(),
                    manager: "Git".into(),
                    ..Default::default()
                },
            );
        }
    }

    fn discover(&mut self, loc: &Location, cancel: &AtomicBool) {
        if let Err(e) = check_directory(&loc.path) {
            self.report_dir(e, false);
            return;
        }
        for (name, path, meta) in self.children(&loc.path, cancel) {
            if cancel.load(Ordering::Relaxed) {
                return;
            }
            let linked = is_linked(&path, &meta);
            let kind = link_kind(&path, &meta);
            if name.starts_with('.') || (!meta.is_dir() && !linked) {
                continue;
            }
            let (dir, problem) = self.resolve(&path);
            if let Some(issue) = problem {
                let key = self.ensure_instance(&path, &name);
                if let Some(it) = self.dirs.get_mut(&key) {
                    it.directory = dir.to_string_lossy().into_owned();
                    it.add_issue(&issue.code, &issue.message);
                }
                self.register(&key, loc, &path, kind);
                continue;
            }
            let skill_md = dir.join("SKILL.md");
            let skill_meta = fs::symlink_metadata(&skill_md);
            if skill_meta.as_ref().is_err_and(|e| e.kind() == std::io::ErrorKind::NotFound) && !linked {
                let loc_slash = loc.path.to_string_lossy().replace('\\', "/");
                if !loc.agent.is_empty() && loc_slash.ends_with("/skills") && loc_slash.contains("/plugins/") {
                    let mut sub = loc.clone();
                    sub.path = dir;
                    self.discover(&sub, cancel);
                }
                continue;
            }
            let base_name = dir
                .file_name()
                .map(|s| s.to_string_lossy().into_owned())
                .unwrap_or(name);
            let key = self.ensure_instance(&dir, &base_name);
            if let Some(it) = self.dirs.get_mut(&key) {
                match skill_meta {
                    Err(e) if e.kind() == std::io::ErrorKind::PermissionDenied => {
                        it.add_issue("permission", "无法读取 SKILL.md，请检查权限。");
                    }
                    Err(_) => {
                        it.add_issue("missing", "找不到 SKILL.md，请核对本机安装。");
                    }
                    Ok(m) if !m.is_file() || is_linked(&skill_md, &m) => {
                        it.add_issue("unverified", "SKILL.md 不是普通文件，未读取内容。");
                    }
                    Ok(_) => it.present = true,
                }
            }
            self.register(&key, loc, &path, kind);
        }
    }

    fn apply_records(&mut self, cancel: &AtomicBool) {
        let mut groups: HashMap<String, Vec<Location>> = HashMap::new();
        for loc in &self.roots {
            if loc.scope == "library" && loc.project.is_empty() {
                groups.insert("magpie".into(), vec![loc.clone()]);
                continue;
            }
            let slash = loc.path.to_string_lossy().replace('\\', "/");
            if loc.agent.is_empty()
                || loc.path.file_name().and_then(|s| s.to_str()) != Some("skills")
                || slash.contains("/plugins/")
            {
                continue;
            }
            let scope = if loc.scope == "project" {
                path_key(Path::new(&loc.project))
            } else {
                "global".into()
            };
            groups.entry(scope).or_default().push(loc.clone());
        }

        let mut scopes: Vec<String> = groups.keys().cloned().collect();
        scopes.sort();
        for scope in scopes {
            let roots = &groups[&scope];
            let Some(recs) = self.records.get(&scope).cloned() else {
                continue;
            };
            for mut r in recs {
                if cancel.load(Ordering::Relaxed) {
                    return;
                }
                if !safe_name(&r.name) {
                    self.warn("invalid_name", "管理记录包含无效技能名，已跳过。");
                    continue;
                }
                r.evidence.agents = r.agents.join("、");
                let canonical = roots[0].path.join(&r.name);
                let mut targets: Vec<String> = Vec::new();
                if let Some(dk) = self.paths.get(&path_key(&canonical)) {
                    targets.push(dk.clone());
                }
                let mut copies: Vec<String> = Vec::new();
                for loc in &roots[1..] {
                    let Some(dk) = self.paths.get(&path_key(&loc.path.join(&r.name))) else {
                        continue;
                    };
                    if targets.contains(dk) {
                        continue;
                    }
                    if agent_listed(&r.agents, &loc.agent) {
                        targets.push(dk.clone());
                    } else if !copies.contains(dk) {
                        copies.push(dk.clone());
                    }
                }
                if targets.is_empty() && r.agents.is_empty() && copies.len() == 1 {
                    if let Some(it) = self.dirs.get(&copies[0]) {
                        if direct_entry(it, &r.name) {
                            targets = copies;
                        }
                    }
                }
                if targets.is_empty() {
                    let dk = self.ensure_instance(&canonical, &r.name);
                    if let Some(it) = self.dirs.get_mut(&dk) {
                        it.scope = roots[0].scope.clone();
                        it.project = roots[0].project.clone();
                        it.add_issue("missing", "管理器有记录但未找到对应的安装位置，请核对本机文件。");
                    }
                    targets.push(dk);
                }
                for dk in targets {
                    if let Some(it) = self.dirs.get_mut(&dk) {
                        let base_dir = Path::new(&it.directory)
                            .file_name()
                            .map(|s| s.to_string_lossy().into_owned())
                            .unwrap_or_default();
                        if scope == "magpie" || it.name == base_dir {
                            it.name = r.name.clone();
                        }
                        if safe_name(&r.original) && r.original != r.name {
                            it.original = r.original.clone();
                        } else if it.original == base_dir {
                            it.original = it.name.clone();
                        }
                        it.add_source(r.evidence.clone());
                        if r.pending {
                            it.add_issue("pending", "管理器标记为待拉取，请在原管理器检查同步。");
                        }
                        if r.missing {
                            it.add_issue("missing", "管理器报告文件不完整，请核对本机文件。");
                        }
                    }
                }
            }
        }
    }

    fn scan(&mut self, p: &Preferences, history: &[Usage], cancel: &AtomicBool) {
        self.configure(p, cancel);
        let roots = self.roots.clone();
        for loc in &roots {
            if cancel.load(Ordering::Relaxed) {
                return;
            }
            self.discover(loc, cancel);
        }
        self.apply_records(cancel);
        for (dk, src) in self.checkouts.clone() {
            if let Some(it) = self.dirs.get_mut(&dk) {
                if it.sources.is_empty() {
                    it.maintenance = it.directory.clone();
                    it.add_source(src);
                }
            }
        }

        let mut keys: Vec<String> = self.dirs.keys().cloned().collect();
        keys.sort_by(|a, b| {
            let ia = &self.dirs[a];
            let ib = &self.dirs[b];
            ia.name.cmp(&ib.name).then_with(|| ia.id.cmp(&ib.id))
        });

        self.analyze(&keys, cancel);
        self.attribute(history, &keys, cancel);

        let mut sources = HashSet::new();
        for dk in &keys {
            if cancel.load(Ordering::Relaxed) {
                return;
            }
            let it = self.dirs[dk].clone();
            if it.present {
                self.report.copies += 1;
                let sk = source_key(&it);
                sources.insert(if sk.is_empty() { it.id.clone() } else { sk });
            }
            self.report.entrances += it.entries.len();
            self.report.items.push(it);
        }
        self.report.skills = sources.len();
    }

    fn analyze(&mut self, keys: &[String], cancel: &AtomicBool) {
        let mut by_name: HashMap<String, Vec<String>> = HashMap::new();
        let mut by_source: HashMap<String, Vec<String>> = HashMap::new();

        for dk in keys {
            if cancel.load(Ordering::Relaxed) {
                return;
            }
            let mut it = self.dirs[dk].clone();
            describe(&mut it, cancel);
            if it.present {
                let sk = source_key(&it);
                if !sk.is_empty() {
                    by_source.entry(sk).or_default().push(dk.clone());
                }
                by_name.entry(it.original.clone()).or_default().push(dk.clone());
            }
            self.dirs.insert(dk.clone(), it);
        }

        for dk in keys {
            if cancel.load(Ordering::Relaxed) {
                return;
            }
            let snap = self.dirs[dk].clone();
            if !snap.present {
                continue;
            }
            let sk = source_key(&snap);
            let repo = unique_repo(&snap);
            let mut extra_issues: Vec<(&'static str, String)> = Vec::new();
            let mut maintenance = snap.maintenance.clone();

            if !sk.is_empty() && maintenance.is_empty() {
                let mut locs = Vec::new();
                if let Some(group) = by_source.get(&sk) {
                    for ok in group {
                        let other = &self.dirs[ok];
                        if other
                            .sources
                            .iter()
                            .any(|src| src.origin == ".git/config" && other.maintenance == other.directory)
                            && !locs.contains(&other.directory)
                        {
                            locs.push(other.directory.clone());
                        }
                    }
                }
                if locs.len() == 1 {
                    maintenance = format!("已选仓库同源目录 · {}", locs[0]);
                }
            }

            if let Some(group) = by_name.get(&snap.original) {
                for ok in group {
                    if ok == dk {
                        continue;
                    }
                    let other = &self.dirs[ok];
                    if !overlap(&snap, other) {
                        continue;
                    }
                    let o_repo = unique_repo(other);
                    let o_sk = source_key(other);
                    if (!repo.is_empty() && !o_repo.is_empty() && repo != o_repo)
                        || (!sk.is_empty() && !o_sk.is_empty() && sk != o_sk)
                    {
                        extra_issues.push(("multiple-sources", "同名技能存在不同来源，请确认当前入口。".into()));
                        break;
                    }
                }
            }

            if !sk.is_empty() {
                if let Some(group) = by_source.get(&sk) {
                    for ok in group {
                        if ok != dk && overlap(&snap, &self.dirs[ok]) {
                            extra_issues.push(("duplicate", "同一来源有多个可见副本，请对比文件并确认使用位置。".into()));
                            break;
                        }
                    }
                }
            }

            let link_issues = self.check_links(&snap, cancel);
            if let Some(it) = self.dirs.get_mut(dk) {
                it.maintenance = maintenance;
                for (c, m) in extra_issues {
                    it.add_issue(c, &m);
                }
                for iss in link_issues {
                    it.add_issue(&iss.code, &iss.message);
                }
            }
        }
    }

    fn check_links(&self, it: &Installation, cancel: &AtomicBool) -> Vec<Issue> {
        let mut out = Vec::new();
        let mut seen = HashSet::new();
        let preview = read_skill_file(Path::new(&it.directory), Path::new("SKILL.md"), &mut seen, false);
        if preview.directory.is_empty() {
            out.push(Issue {
                code: "permission".into(),
                message: "无法读取技能正文，请核对文件及目录权限。".into(),
            });
            return out;
        }
        if preview.truncated {
            out.push(Issue {
                code: "truncated".into(),
                message: "技能正文较长，仅检查前 256 KiB 中的引用。".into(),
            });
        }
        let mut roots = vec![PathBuf::from(&it.directory)];
        for e in &it.entries {
            let pb = PathBuf::from(&e.path);
            if !roots.contains(&pb) {
                roots.push(pb);
            }
        }
        let my_repo = unique_repo(it);
        let my_sk = source_key(it);
        for link in suite_targets(&preview.content) {
            for root in &roots {
                if cancel.load(Ordering::Relaxed) {
                    return out;
                }
                let mut label = link.to_string_lossy().replace('\\', "/");
                if roots.len() > 1 {
                    label = format!("{label}（{}）", root.to_string_lossy());
                }
                let joined = normalize_clean(&root.join(&link));
                let dir = joined.parent().unwrap_or_else(|| Path::new(""));
                let dst = self.paths.get(&path_key(dir)).and_then(|k| self.dirs.get(k));
                match dst {
                    None if !self.trusted(dir) => out.push(Issue {
                        code: "reference-unknown".into(),
                        message: format!("{label} 超出可信范围，未核验来源。"),
                    }),
                    Some(d) if !d.present && d.issues.iter().any(|i| !matches!(i.code.as_str(), "missing" | "broken" | "unknown")) => {
                        out.push(Issue {
                            code: "reference-unknown".into(),
                            message: format!("{label} 目标不可读，无法确认来源。"),
                        })
                    }
                    None => out.push(Issue {
                        code: "reference-missing".into(),
                        message: format!("{label} 目标缺失，请核对套件成员及安装名。"),
                    }),
                    Some(d) if !d.present => out.push(Issue {
                        code: "reference-missing".into(),
                        message: format!("{label} 目标缺失，请核对套件成员及安装名。"),
                    }),
                    Some(d) => {
                        let d_repo = unique_repo(d);
                        let d_sk = source_key(d);
                        if my_repo.is_empty() || d_repo.is_empty() {
                            out.push(Issue {
                                code: "reference-unknown".into(),
                                message: format!("{label} 来源未知，请核对目标安装记录。"),
                            });
                        } else if my_repo != d_repo {
                            out.push(Issue {
                                code: "reference-cross".into(),
                                message: format!("{label} 指向另一来源，请核对旧副本。"),
                            });
                        } else if my_sk.is_empty() || d_sk.is_empty() {
                            out.push(Issue {
                                code: "reference-unknown".into(),
                                message: format!("{label} 仓库内路径不明确，无法核验引用。"),
                            });
                        } else {
                            let from = my_sk.split_once("//").map(|(_, f)| f).unwrap_or("");
                            let to = d_sk.split_once("//").map(|(_, t)| t).unwrap_or("");
                            let combined = normalize_clean(Path::new(&format!(
                                "{from}/{}",
                                link.to_string_lossy().replace('\\', "/")
                            )));
                            let want = combined
                                .parent()
                                .map(|p| p.to_string_lossy().replace('\\', "/"))
                                .unwrap_or_default();
                            if want != to {
                                out.push(Issue {
                                    code: "reference-cross".into(),
                                    message: format!("{label} 指向同仓库的其他目录，请核对套件路径。"),
                                });
                            }
                        }
                    }
                }
            }
        }
        out
    }

    fn attribute(&mut self, records: &[Usage], keys: &[String], cancel: &AtomicBool) {
        let mut names_map: HashMap<String, Vec<String>> = HashMap::new();
        for dk in keys {
            let it = &self.dirs[dk];
            if !it.present {
                continue;
            }
            let mut ks = vec![it.name.clone()];
            if !ks.contains(&it.original) {
                ks.push(it.original.clone());
            }
            for e in &it.entries {
                if let Some(b) = Path::new(&e.path).file_name().map(|s| s.to_string_lossy().into_owned()) {
                    if !ks.contains(&b) {
                        ks.push(b);
                    }
                }
            }
            for k in ks {
                names_map.entry(k).or_default().push(dk.clone());
            }
        }

        let mut historical = HashSet::new();
        let mut last_at: HashMap<String, chrono::DateTime<chrono::FixedOffset>> = HashMap::new();

        for u in records {
            if cancel.load(Ordering::Relaxed) {
                return;
            }
            historical.insert(u.skill.clone());
            let mut hit: Option<String> = None;
            let u_file = Path::new(&u.file);
            if u_file
                .file_name()
                .and_then(|s| s.to_str())
                .is_some_and(|s| s.eq_ignore_ascii_case("SKILL.md"))
            {
                let full = if u_file.is_relative() && !u.directory.is_empty() && local_path(Path::new(&u.directory)) {
                    Path::new(&u.directory).join(u_file)
                } else {
                    u_file.to_path_buf()
                };
                if local_path(&full) {
                    if let Some(dir) = full.parent() {
                        hit = self.paths.get(&path_key(dir)).cloned();
                    }
                    if hit.is_none() {
                        continue;
                    }
                }
            }
            if hit.is_none() {
                let short = u.skill.split_once(':').map(|(_, s)| s).unwrap_or(&u.skill);
                let mut candidates = Vec::new();
                if let Some(list) = names_map.get(short) {
                    for dk in list {
                        let it = &self.dirs[dk];
                        for e in &it.entries {
                            if e.agent != u.agent && e.agent != "共享" {
                                continue;
                            }
                            if !e.project.is_empty() && !u.directory.is_empty() {
                                let ep = path_key(Path::new(&e.project));
                                let ud = path_key(Path::new(&u.directory));
                                if ud != ep && !ud.starts_with(&format!("{ep}\\")) && !ud.starts_with(&format!("{ep}/")) {
                                    continue;
                                }
                            }
                            candidates.push(dk.clone());
                            break;
                        }
                    }
                }
                if candidates.len() != 1 {
                    for dk in candidates {
                        if let Some(it) = self.dirs.get_mut(&dk) {
                            it.ambiguous = true;
                            it.add_issue("ambiguous", "同名记录归属不确定，请核对会话中的实际路径。");
                        }
                    }
                    continue;
                }
                hit = candidates.into_iter().next();
            }
            if let Some(dk) = hit {
                if let Some(it) = self.dirs.get_mut(&dk) {
                    if !it.present {
                        continue;
                    }
                    it.count += 1;
                    let prev = last_at.get(&dk).copied();
                    if prev.is_none_or(|p| u.at > p) {
                        last_at.insert(dk.clone(), u.at);
                        it.last = u.at.to_rfc3339();
                    }
                }
            }
        }
        self.report.historical = historical.len();
    }
}

fn describe(it: &mut Installation, cancel: &AtomicBool) {
    let mut managers = Vec::new();
    let mut sources = Vec::new();
    let mut labels = Vec::new();
    for e in &it.sources {
        push_distinct(&mut managers, &e.manager);
        if e.repo.is_empty() {
            if !e.dir.is_empty() {
                push_distinct(&mut sources, &e.dir);
                push_distinct(&mut labels, &format!("本机目录 {}", &short_id(&e.dir)[..10]));
            }
            continue;
        }
        let name = if e.path.is_empty() {
            e.repo.clone()
        } else {
            format!("{} / {}", e.repo, e.path)
        };
        push_distinct(&mut sources, &name);
        push_distinct(
            &mut labels,
            &format!("来源 {} · {}", &short_id(&e.repo)[..10], &short_id(&name)[..10]),
        );
    }
    it.distribution = sources.join("；");
    it.manager = if managers.is_empty() {
        "未知".into()
    } else {
        managers.join("、")
    };
    it.safe_source = if labels.is_empty() {
        format!("未知来源 · {}", &it.id[..10])
    } else {
        labels.join("；")
    };
    if managers.len() > 1 {
        it.add_issue("managers", "多个工具指向同一目录，请先确认由谁负责更新。");
    }
    if sources.len() > 1 && (source_key(it).is_empty() || unique_repo(it).is_empty()) {
        it.add_issue("conflict", "安装记录中的来源不一致，请核对各份记录。");
    }
    if sources.is_empty() {
        it.add_issue("unknown", "来源未知，请核对本机安装记录。");
    }
    if it.name != it.original {
        it.add_issue("alias", "安装名与原名不同，请检查套件内的相对引用。");
    }
    if !it.entries.is_empty()
        && matches!(it.original.as_str(), "hmck" | "kube-token" | "argo-token" | "npm-token")
    {
        it.add_issue("potential", "配套 CLI 也可写入技能，存在潜在冲突。请确认更新工具。");
    }
    if it.present {
        let (baseline, issues) = check_baseline(it, cancel);
        it.baseline = baseline;
        for iss in issues {
            it.add_issue(&iss.code, &iss.message);
        }
    }
}

fn push_distinct(list: &mut Vec<String>, val: &str) {
    if !val.is_empty() && !list.iter().any(|x| x == val) {
        list.push(val.to_string());
    }
}

fn unique_repo(it: &Installation) -> String {
    let mut repo = "";
    for e in &it.sources {
        if e.repo.is_empty() {
            continue;
        }
        if !repo.is_empty() && repo != e.repo {
            return String::new();
        }
        repo = &e.repo;
    }
    repo.to_string()
}

fn source_key(it: &Installation) -> String {
    if unique_repo(it).is_empty() {
        return String::new();
    }
    let mut key = String::new();
    for e in &it.sources {
        if e.repo.is_empty() || e.path.is_empty() {
            continue;
        }
        let id = format!("{}//{}", e.repo, e.path);
        if !key.is_empty() && key != id {
            return String::new();
        }
        key = id;
    }
    key
}

fn overlap(a: &Installation, b: &Installation) -> bool {
    for x in &a.entries {
        for y in &b.entries {
            if !x.project.is_empty()
                && !y.project.is_empty()
                && path_key(Path::new(&x.project)) != path_key(Path::new(&y.project))
            {
                continue;
            }
            if x.agent == y.agent || x.agent == "共享" || y.agent == "共享" {
                return true;
            }
        }
    }
    false
}

fn direct_entry(it: &Installation, name: &str) -> bool {
    it.entries.iter().any(|e| {
        Path::new(&e.path).file_name().and_then(|s| s.to_str()) == Some(name)
            && path_key(Path::new(&e.path)) == path_key(Path::new(&it.directory))
    })
}

fn safe_name(n: &str) -> bool {
    valid_name_re().is_match(n) && n != "." && n != ".." && !n.contains(['/', '\\', ':'])
}

fn agent_listed(agents: &[String], agent: &str) -> bool {
    agents.iter().any(|a| {
        let low = a.to_lowercase().replace('-', " ");
        low == agent.to_lowercase() || (agent == CLAUDE && low == "claude")
    })
}

fn repository_origin(root: &Path) -> String {
    let cfg = root.join(".git").join("config");
    let Ok(f) = File::open(cfg) else {
        return String::new();
    };
    let reader = BufReader::new(f.take(256 << 10));
    let mut in_origin = false;
    for line in reader.lines().map_while(Result::ok) {
        let l = line.trim();
        if l.starts_with('[') {
            in_origin = l.eq_ignore_ascii_case("[remote \"origin\"]");
        } else if in_origin {
            if let Some((k, v)) = l.split_once('=') {
                if k.trim().eq_ignore_ascii_case("url") {
                    return normalize_repo(v.trim().trim_matches('"'));
                }
            }
        }
    }
    String::new()
}

impl Tracker {
    pub fn inventory_with_cancel(&self, project: &str, cancel: &Arc<AtomicBool>) -> InventoryReport {
        let seq = {
            let mut st = self.inventory.lock().unwrap_or_else(|e| e.into_inner());
            st.seq += 1;
            st.seq
        };
        let mut scanner = Scanner::new();
        let mut p = match load_settings("", "") {
            Ok(prefs) => prefs,
            Err(_) => {
                scanner.warn("settings", "扫描设置损坏或不可读，已使用默认目录。");
                Preferences::default()
            }
        };
        if !project.is_empty() {
            p.projects = project.to_string();
        }
        let history = self
            .inner
            .read()
            .unwrap_or_else(|e| e.into_inner())
            .records
            .clone();
        scanner.scan(&p, &history, cancel);

        let mut st = self.inventory.lock().unwrap_or_else(|e| e.into_inner());
        if cancel.load(Ordering::Relaxed) || st.seq != seq {
            return InventoryReport {
                cancelled: true,
                diagnostics: vec![Issue {
                    code: "cancelled".into(),
                    message: "扫描已取消或超时，请缩小范围后刷新。".into(),
                }],
                ..Default::default()
            };
        }
        st.dirs.clear();
        for item in &scanner.report.items {
            if item.present {
                st.dirs.insert(item.id.clone(), PathBuf::from(&item.directory));
            }
        }
        scanner.report
    }

    fn inventory_path(&self, id: &str) -> Option<PathBuf> {
        let st = self.inventory.lock().unwrap_or_else(|e| e.into_inner());
        let dir = st.dirs.get(id)?.clone();
        if plain_dir(&dir) {
            Some(dir)
        } else {
            None
        }
    }

    pub fn inventory_preview(&self, id: &str) -> SkillPreview {
        let Some(dir) = self.inventory_path(id) else {
            return SkillPreview::default();
        };
        let mut seen = HashSet::new();
        read_skill_file(&dir, Path::new("SKILL.md"), &mut seen, true)
    }

    pub fn inventory_diff(&self, left: &str, right: &str) -> FileDiff {
        let (Some(a), Some(b)) = (self.inventory_path(left), self.inventory_path(right)) else {
            return FileDiff {
                issues: vec![Issue {
                    code: "unavailable".into(),
                    message: "实例不可用，请刷新技能库。".into(),
                }],
                ..Default::default()
            };
        };
        let cancel = AtomicBool::new(false);
        compare_folders(&a, &b, &cancel)
    }
}
