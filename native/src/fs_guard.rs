use crate::types::FileRevision;
use sha2::{Digest, Sha256};
use std::fs::{self, File, Metadata};
use std::io::{self, Read};
use std::path::{Component, Path, PathBuf};

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum DirCheckError {
    NotFound,
    Permission,
    Linked(PathBuf),
    Invalid,
}

pub fn local_path(p: &Path) -> bool {
    if !p.is_absolute() {
        return false;
    }
    let s = p.to_string_lossy().replace('\\', "/");
    !s.starts_with("//")
}

pub fn is_reparse_point(meta: &Metadata) -> bool {
    #[cfg(windows)]
    {
        use std::os::windows::fs::MetadataExt;
        const FILE_ATTRIBUTE_REPARSE_POINT: u32 = 0x0400;
        (meta.file_attributes() & FILE_ATTRIBUTE_REPARSE_POINT) != 0
    }
    #[cfg(not(windows))]
    {
        meta.file_type().is_symlink()
    }
}

pub fn is_junction(path: &Path, meta: &Metadata) -> bool {
    #[cfg(windows)]
    {
        if !is_reparse_point(meta) {
            return false;
        }
        use std::os::windows::ffi::OsStrExt;
        use windows_sys::Win32::Foundation::INVALID_HANDLE_VALUE;
        use windows_sys::Win32::Storage::FileSystem::{
            FindClose, FindFirstFileW, WIN32_FIND_DATAW,
        };
        const IO_REPARSE_TAG_MOUNT_POINT: u32 = 0xA000_0003;
        let wide: Vec<u16> = path
            .as_os_str()
            .encode_wide()
            .chain(std::iter::once(0))
            .collect();
        let mut data: WIN32_FIND_DATAW = unsafe { std::mem::zeroed() };
        let handle = unsafe { FindFirstFileW(wide.as_ptr(), &mut data) };
        if handle == INVALID_HANDLE_VALUE {
            return false;
        }
        unsafe { FindClose(handle) };
        data.dwReserved0 == IO_REPARSE_TAG_MOUNT_POINT
    }
    #[cfg(not(windows))]
    {
        let _ = (path, meta);
        false
    }
}

pub fn is_linked(path: &Path, meta: &Metadata) -> bool {
    meta.file_type().is_symlink() || is_junction(path, meta)
}

pub fn link_kind(path: &Path, meta: &Metadata) -> &'static str {
    if is_junction(path, meta) {
        "junction"
    } else if meta.file_type().is_symlink() {
        "symlink"
    } else {
        "direct"
    }
}

pub fn check_directory(dir: &Path) -> Result<PathBuf, DirCheckError> {
    if !local_path(dir) {
        return Err(DirCheckError::Invalid);
    }
    let mut cur = PathBuf::new();
    for comp in dir.components() {
        match comp {
            Component::Prefix(p) => cur.push(p.as_os_str()),
            Component::RootDir => cur.push(comp.as_os_str()),
            Component::CurDir => continue,
            Component::ParentDir => return Err(DirCheckError::Invalid),
            Component::Normal(part) => {
                cur.push(part);
                let meta = match fs::symlink_metadata(&cur) {
                    Ok(m) => m,
                    Err(e) if e.kind() == io::ErrorKind::NotFound => {
                        return Err(DirCheckError::NotFound)
                    }
                    Err(e) if e.kind() == io::ErrorKind::PermissionDenied => {
                        return Err(DirCheckError::Permission)
                    }
                    Err(_) => return Err(DirCheckError::Invalid),
                };
                if is_linked(&cur, &meta) {
                    return Err(DirCheckError::Linked(cur));
                }
                if !meta.is_dir() {
                    return Err(DirCheckError::Invalid);
                }
            }
        }
    }
    Ok(cur)
}

pub fn plain_dir(dir: &Path) -> bool {
    local_path(dir) && check_directory(dir).is_ok()
}

pub fn is_relative_safe(rel: &Path) -> bool {
    if rel.is_absolute() {
        return false;
    }
    let s = rel.to_string_lossy();
    if s.contains('\0') {
        return false;
    }
    for comp in rel.components() {
        match comp {
            Component::Normal(_) | Component::CurDir => {}
            _ => return false,
        }
    }
    true
}

/// Resolve a relative path under `root`, rejecting any symlink/junction escape.
pub fn open_under_root(root: &Path, rel: &Path, max_bytes: usize) -> io::Result<(PathBuf, Vec<u8>, bool)> {
    if !local_path(root) || !is_relative_safe(rel) {
        return Err(io::Error::new(io::ErrorKind::PermissionDenied, "unsafe path"));
    }
    check_directory(root).map_err(|_| io::Error::new(io::ErrorKind::PermissionDenied, "unsafe root"))?;
    let mut cur = root.to_path_buf();
    let comps: Vec<_> = rel.components().filter_map(|c| match c {
        Component::Normal(p) => Some(p),
        _ => None,
    }).collect();
    if comps.is_empty() {
        return Err(io::Error::new(io::ErrorKind::InvalidInput, "empty relative path"));
    }
    for (i, part) in comps.iter().enumerate() {
        cur.push(part);
        let meta = fs::symlink_metadata(&cur)?;
        if is_linked(&cur, &meta) {
            return Err(io::Error::new(io::ErrorKind::PermissionDenied, "symlink rejected"));
        }
        let is_last = i + 1 == comps.len();
        if is_last {
            if !meta.is_file() {
                return Err(io::Error::new(io::ErrorKind::InvalidInput, "not a regular file"));
            }
        } else if !meta.is_dir() {
            return Err(io::Error::new(io::ErrorKind::NotADirectory, "not a directory"));
        }
    }
    let f = File::open(&cur)?;
    let mut buf = Vec::new();
    let limit = (max_bytes as u64).saturating_add(1);
    f.take(limit).read_to_end(&mut buf)?;
    let truncated = buf.len() > max_bytes;
    if truncated {
        let mut end = max_bytes;
        while end > 0 && (buf[end] & 0xC0) == 0x80 {
            end -= 1;
        }
        buf.truncate(end);
    }
    Ok((cur, buf, truncated))
}

pub fn read_small_file(path: &Path, max_bytes: usize) -> io::Result<Vec<u8>> {
    let f = File::open(path)?;
    let mut buf = Vec::new();
    f.take(max_bytes as u64).read_to_end(&mut buf)?;
    Ok(buf)
}

pub fn path_key(path: &Path) -> String {
    let cleaned = normalize_clean(path);
    #[cfg(windows)]
    {
        cleaned.to_string_lossy().to_lowercase()
    }
    #[cfg(not(windows))]
    {
        cleaned.to_string_lossy().into_owned()
    }
}

pub fn normalize_clean(path: &Path) -> PathBuf {
    let mut out = PathBuf::new();
    for comp in path.components() {
        match comp {
            Component::CurDir => {}
            Component::ParentDir => match out.components().next_back() {
                Some(Component::Normal(_)) => {
                    out.pop();
                }
                Some(Component::RootDir) | Some(Component::Prefix(_)) => {}
                _ => out.push(comp.as_os_str()),
            },
            other => out.push(other.as_os_str()),
        }
    }
    out
}

pub fn short_id(s: &str) -> String {
    let sum = Sha256::digest(s.as_bytes());
    hex::encode(sum)[..24].to_string()
}

pub fn expand_base(dir: &Path) -> PathBuf {
    #[cfg(windows)]
    {
        if dir.to_string_lossy().contains('~') && plain_dir(dir) {
            if let Ok(long) = fs::canonicalize(dir) {
                return strip_verbatim(long);
            }
        }
    }
    dir.to_path_buf()
}

#[cfg(windows)]
pub fn strip_verbatim(p: PathBuf) -> PathBuf {
    let s = p.to_string_lossy();
    if let Some(rest) = s.strip_prefix(r"\\?\UNC\") {
        return PathBuf::from(format!(r"\\{rest}"));
    }
    if let Some(rest) = s.strip_prefix(r"\\?\") {
        return PathBuf::from(rest);
    }
    p
}

#[cfg(not(windows))]
pub fn strip_verbatim(p: PathBuf) -> PathBuf {
    p
}

pub fn user_home_dir() -> Option<PathBuf> {
    #[cfg(windows)]
    {
        if let Some(p) = std::env::var_os("USERPROFILE").filter(|s| !s.is_empty()) {
            return Some(PathBuf::from(p));
        }
        std::env::var_os("HOME").filter(|s| !s.is_empty()).map(PathBuf::from)
    }
    #[cfg(not(windows))]
    {
        std::env::var_os("HOME").filter(|s| !s.is_empty()).map(PathBuf::from)
    }
}

pub fn user_cache_dir() -> Option<PathBuf> {
    #[cfg(windows)]
    {
        std::env::var_os("LOCALAPPDATA")
            .filter(|s| !s.is_empty())
            .map(PathBuf::from)
    }
    #[cfg(target_os = "macos")]
    {
        user_home_dir().map(|h| h.join("Library").join("Caches"))
    }
    #[cfg(all(unix, not(target_os = "macos")))]
    {
        std::env::var_os("XDG_CACHE_HOME")
            .filter(|s| !s.is_empty())
            .map(PathBuf::from)
            .or_else(|| user_home_dir().map(|h| h.join(".cache")))
    }
}

pub fn file_revision(file: &File, meta: &Metadata) -> FileRevision {
    #[cfg(windows)]
    {
        use std::os::windows::io::AsRawHandle;
        use windows_sys::Win32::Foundation::HANDLE;
        use windows_sys::Win32::Storage::FileSystem::{
            GetFileInformationByHandle, BY_HANDLE_FILE_INFORMATION,
        };
        let mut info: BY_HANDLE_FILE_INFORMATION = unsafe { std::mem::zeroed() };
        let ok = unsafe { GetFileInformationByHandle(file.as_raw_handle() as HANDLE, &mut info) };
        if ok != 0 {
            let id = ((info.nFileIndexHigh as u64) << 32) | (info.nFileIndexLow as u64);
            let created = ((info.ftCreationTime.dwHighDateTime as i64) << 32)
                | (info.ftCreationTime.dwLowDateTime as i64);
            let modified = ((info.ftLastWriteTime.dwHighDateTime as i64) << 32)
                | (info.ftLastWriteTime.dwLowDateTime as i64);
            let size = ((info.nFileSizeHigh as i64) << 32) | (info.nFileSizeLow as i64);
            return FileRevision {
                volume: info.dwVolumeSerialNumber as u64,
                id,
                created,
                changed: 0,
                modified,
                size,
            };
        }
        let _ = meta;
        FileRevision::default()
    }
    #[cfg(unix)]
    {
        use std::os::unix::fs::MetadataExt;
        let _ = file;
        FileRevision {
            volume: meta.dev(),
            id: meta.ino(),
            created: 0,
            changed: meta.ctime().saturating_mul(1_000_000_000).saturating_add(meta.ctime_nsec()),
            modified: meta.mtime().saturating_mul(1_000_000_000).saturating_add(meta.mtime_nsec()),
            size: meta.size() as i64,
        }
    }
    #[cfg(not(any(windows, unix)))]
    {
        let _ = (file, meta);
        FileRevision::default()
    }
}

pub fn same_file_identity(a_file: &File, a_meta: &Metadata, b_path: &Path) -> bool {
    let Ok(b_meta) = fs::symlink_metadata(b_path) else {
        return false;
    };
    if !b_meta.is_file() {
        return false;
    }
    let rev_a = file_revision(a_file, a_meta);
    let Ok(b_file) = File::open(b_path) else {
        return false;
    };
    let rev_b = file_revision(&b_file, &b_meta);
    if rev_a != FileRevision::default() {
        rev_a == rev_b
    } else {
        a_meta.len() == b_meta.len() && a_meta.modified().ok() == b_meta.modified().ok()
    }
}
