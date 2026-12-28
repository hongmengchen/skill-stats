use crate::fs_guard::{check_directory, is_linked, user_home_dir, DirCheckError};
use crate::types::{Preferences, ANTIGRAVITY, CLAUDE, CODEX};
use serde::Serialize;
use std::collections::HashMap;
use std::fs::{self, OpenOptions};
use std::io::Write;
use std::path::{Path, PathBuf};
use std::time::{SystemTime, UNIX_EPOCH};

pub fn profile_file(name: &str) -> Result<PathBuf, String> {
    let root = std::env::var_os("HMCK_V2_ROOT")
        .filter(|s| !s.is_empty())
        .map(PathBuf::from)
        .ok_or_else(|| "HMCK_V2_ROOT 需要绝对路径".to_string())?;
    if !root.is_absolute() {
        return Err("HMCK_V2_ROOT 需要绝对路径".into());
    }
    let dir = root.join("skill-stats");
    match check_directory(&dir) {
        Ok(_) | Err(DirCheckError::NotFound) => {}
        Err(_) => return Err("技能统计配置目录不可用".into()),
    }
    let file = dir.join(name);
    if let Ok(meta) = fs::symlink_metadata(&file) {
        if is_linked(&file, &meta) || !meta.is_file() {
            return Err("技能统计配置文件不可用".into());
        }
    }
    Ok(file)
}

pub fn settings_file() -> Result<PathBuf, String> {
    if std::env::var_os("HMCK_V2_ROOT")
        .filter(|s| !s.is_empty())
        .is_some()
    {
        return profile_file("settings.json");
    }
    let home = user_home_dir().ok_or_else(|| "无法定位本机用户目录".to_string())?;
    Ok(home.join(".config").join("hmck").join("skill-stats").join("settings.json"))
}

pub fn load_settings(cx: &str, cc: &str) -> Result<Preferences, String> {
    let file = settings_file()?;
    match fs::read(&file) {
        Ok(data) => serde_json::from_slice::<Preferences>(&data)
            .map_err(|e| format!("settings invalid: {e}")),
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => {
            if std::env::var_os("HMCK_V2_ROOT")
                .filter(|s| !s.is_empty())
                .is_some()
            {
                return Ok(Preferences {
                    theme: "system".into(),
                    ..Default::default()
                });
            }
            let p = Preferences {
                codex: cx.into(),
                claude: cc.into(),
                theme: "system".into(),
                ..Default::default()
            };
            if !cx.is_empty() || !cc.is_empty() {
                match store_json(&file, &p, true) {
                    Ok(()) => {}
                    Err(err) if err.kind() == std::io::ErrorKind::AlreadyExists => {
                        return load_settings("", "");
                    }
                    Err(err) => return Err(err.to_string()),
                }
            }
            Ok(p)
        }
        Err(e) => Err(e.to_string()),
    }
}

pub fn save_settings(p: &Preferences) -> Result<(), String> {
    let file = settings_file()?;
    store_json(&file, p, false).map_err(|e| e.to_string())
}

pub fn store_json<T: Serialize>(file: &Path, value: &T, initial: bool) -> std::io::Result<()> {
    let dir = file
        .parent()
        .ok_or_else(|| std::io::Error::new(std::io::ErrorKind::InvalidInput, "no parent dir"))?;
    fs::create_dir_all(dir)?;
    let bytes = serde_json::to_vec(value)
        .map_err(|e| std::io::Error::new(std::io::ErrorKind::InvalidData, e))?;
    if initial {
        let mut f = OpenOptions::new().write(true).create_new(true).open(file)?;
        f.write_all(&bytes)?;
        f.write_all(b"\n")?;
        return f.sync_all();
    }
    let stamp = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_nanos();
    let tmp = dir.join(format!("settings-{}-{stamp}.tmp", std::process::id()));
    {
        let mut f = OpenOptions::new().write(true).create_new(true).open(&tmp)?;
        f.write_all(&bytes)?;
        f.write_all(b"\n")?;
        f.sync_all()?;
    }
    if let Err(e) = fs::rename(&tmp, file) {
        #[cfg(windows)]
        {
            if file.exists() {
                let _ = fs::remove_file(file);
                if let Err(e2) = fs::rename(&tmp, file) {
                    let _ = fs::remove_file(&tmp);
                    return Err(e2);
                }
                return Ok(());
            }
        }
        let _ = fs::remove_file(&tmp);
        return Err(e);
    }
    Ok(())
}

pub fn agent_homes(custom_codex: &str, custom_claude: &str, custom_gemini: &str) -> HashMap<&'static str, PathBuf> {
    let home = user_home_dir().unwrap_or_default();
    let codex_home = if !custom_codex.is_empty() {
        PathBuf::from(custom_codex)
    } else if let Some(v) = std::env::var_os("CODEX_HOME").filter(|s| !s.is_empty()) {
        PathBuf::from(v)
    } else {
        home.join(".codex")
    };
    let claude_home = if !custom_claude.is_empty() {
        PathBuf::from(custom_claude)
    } else if let Some(v) = std::env::var_os("CLAUDE_CONFIG_DIR").filter(|s| !s.is_empty()) {
        PathBuf::from(v)
    } else {
        home.join(".claude")
    };
    let gemini_home = if !custom_gemini.is_empty() {
        PathBuf::from(custom_gemini)
    } else {
        let base = std::env::var_os("GEMINI_CLI_HOME")
            .filter(|s| !s.is_empty())
            .map(PathBuf::from)
            .unwrap_or(home);
        base.join(".gemini")
    };
    let mut map = HashMap::new();
    map.insert(CODEX, codex_home);
    map.insert(CLAUDE, claude_home);
    map.insert(ANTIGRAVITY, gemini_home);
    map
}
