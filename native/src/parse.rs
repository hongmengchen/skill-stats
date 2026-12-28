use crate::types::{Usage, ANTIGRAVITY, CLAUDE, CODEX};
use chrono::DateTime;
use regex::Regex;
use serde::Deserialize;
use serde_json::Value;
use std::io::{BufRead, BufReader, Read};
use std::path::Path;
use std::sync::OnceLock;

#[derive(Debug, Clone, Default)]
pub struct Transcript {
    pub session: String,
    pub project: String,
    pub turn: String,
    pub directory: String,
    pub title: String,
    pub usages: Vec<Usage>,
    pub skipped: usize,
    pub named: bool,
    pub has_valid_row: bool,
}

pub fn valid_name_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"^[\p{L}\p{N}_.:@/-]{1,200}$").unwrap())
}

fn injected_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"(?s)^<skill>\s*<name>([^<]+)</name>\s*<path>([^<]+)</path>").unwrap())
}

fn command_tag_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"^<command-name>/?([^<]+)</command-name>").unwrap())
}

fn read_command_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        Regex::new(r#"(?im)(?:^|[|;&(]|(?:-command|-l?c)\s+["']?)\s*(?:get-content|cat|type|head|tail|sed|more|bat|gc)\s+([^;\r\n|&]+)"#)
            .unwrap()
    })
}

pub fn skill_file_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        Regex::new(r#"(?i)(?:^|[/\s"'])skills/(?:\.system/)?([^/\s"']+)/skill\.md(?:$|[\s"',)\]])"#)
            .unwrap()
    })
}

fn quoted_cmd_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        Regex::new(r#"(?s)\b(?:cmd|command)\b["']?\s*:\s*(?:"((?:\\.|[^"\\])*)"|'((?:\\.|[^'\\])*)'|`([^`]*)`)"#)
            .unwrap()
    })
}

pub fn project_name(cwd: &str) -> String {
    if cwd.is_empty() {
        return String::new();
    }
    let normalized = cwd.replace('\\', "/");
    let trimmed = normalized.trim_end_matches('/');
    trimmed
        .rsplit('/')
        .next()
        .unwrap_or("")
        .to_string()
}

pub fn short_title(s: &str) -> String {
    let first = s.split('\n').next().unwrap_or("").trim();
    let mut chars = first.char_indices();
    for (count, (pos, _)) in chars.by_ref().enumerate() {
        if count == 120 {
            return format!("{}…", &first[..pos]);
        }
    }
    first.to_string()
}

fn unescape_command(s: &str) -> String {
    s.replace("\\\\", "\\")
        .replace("\\\"", "\"")
        .replace("\\'", "'")
}

fn read_skills(command: &str, mut found: impl FnMut(&str, &str)) {
    let cmd = command.replace('\\', "/");
    for cap in read_command_re().captures_iter(&cmd) {
        let Some(arg) = cap.get(1).map(|m| m.as_str()) else {
            continue;
        };
        for m in skill_file_re().captures_iter(arg) {
            let Some(name_m) = m.get(1) else {
                continue;
            };
            let prefix = &arg[..name_m.start()];
            let mut start = prefix
                .rfind(|c| c == ' ' || c == '\t')
                .map(|i| i + 1)
                .unwrap_or(0);
            if let Some(i) = prefix.rfind(|c| c == '\'' || c == '"') {
                if i == 0 || prefix.as_bytes()[i - 1] == b' ' {
                    start = i + 1;
                }
            }
            let end = (name_m.end() + "/SKILL.md".len()).min(arg.len());
            found(name_m.as_str(), &arg[start..end]);
        }
    }
}

impl Transcript {
    fn record(&mut self, agent: &str, name: &str, source: &str, stamp: &str, evidence: &str, file: &str) {
        let name = name.trim();
        if !valid_name_re().is_match(name) || self.turn.is_empty() {
            return;
        }
        let Ok(at) = DateTime::parse_from_rfc3339(stamp) else {
            self.skipped += 1;
            return;
        };
        self.usages.push(Usage {
            skill: name.to_string(),
            agent: agent.to_string(),
            project: self.project.clone(),
            directory: self.directory.clone(),
            session: self.session.clone(),
            source: source.to_string(),
            title: String::new(),
            session_group: 0,
            file: file.to_string(),
            at,
            turn: self.turn.clone(),
            evidence: evidence.to_string(),
        });
    }

    fn parse_codex(&mut self, line: &str) {
        if !line.contains("SKILL.md")
            && !line.contains("<skill>")
            && !line.contains("turn_context")
            && !line.contains("session_meta")
            && !line.contains("task_started")
            && (!self.title.is_empty() || !line.contains("user_message"))
        {
            if serde_json::from_str::<serde::de::IgnoredAny>(line).is_err() {
                self.skipped += 1;
            }
            return;
        }
        let Ok(row) = serde_json::from_str::<Value>(line) else {
            self.skipped += 1;
            return;
        };
        let row_type = row.get("type").and_then(Value::as_str).unwrap_or("");
        let timestamp = row.get("timestamp").and_then(Value::as_str).unwrap_or("");
        let Some(p) = row.get("payload") else {
            return;
        };
        let p_type = p.get("type").and_then(Value::as_str).unwrap_or("");
        let cwd = p.get("cwd").and_then(Value::as_str).unwrap_or("");
        match row_type {
            "session_meta" => {
                if let Some(id) = p.get("id").and_then(Value::as_str).filter(|s| !s.is_empty()) {
                    self.session = id.to_string();
                }
                self.directory = cwd.to_string();
                self.project = project_name(cwd);
                self.turn = format!("{}/initial", self.session);
            }
            "turn_context" | "event_msg" => {
                if p_type == "user_message" && self.title.is_empty() {
                    if let Some(msg) = p.get("message").and_then(Value::as_str) {
                        self.title = short_title(msg);
                    }
                }
                if row_type == "event_msg" && p_type != "task_started" {
                    return;
                }
                if let Some(tid) = p.get("turn_id").and_then(Value::as_str).filter(|s| !s.is_empty()) {
                    self.turn = tid.to_string();
                }
                if !cwd.is_empty() {
                    self.directory = cwd.to_string();
                    self.project = project_name(cwd);
                }
            }
            "response_item" => {
                let call_id = p.get("call_id").and_then(Value::as_str).unwrap_or("");
                match p_type {
                    "message" => {
                        if p.get("role").and_then(Value::as_str) != Some("user") {
                            return;
                        }
                        if let Some(parts) = p.get("content").and_then(Value::as_array) {
                            for part in parts {
                                let text = part.get("text").and_then(Value::as_str).unwrap_or("").trim();
                                if let Some(cap) = injected_re().captures(text) {
                                    let n = cap.get(1).map(|m| m.as_str()).unwrap_or("");
                                    let f = cap.get(2).map(|m| m.as_str()).unwrap_or("");
                                    self.record(CODEX, n, "显式指定", timestamp, "", f);
                                }
                            }
                        }
                    }
                    "function_call" => {
                        let name = p.get("name").and_then(Value::as_str).unwrap_or("");
                        let arguments = p.get("arguments").and_then(Value::as_str).unwrap_or("");
                        match name {
                            "exec_command" | "shell_command" | "shell" => {
                                let Ok(args) = serde_json::from_str::<Value>(arguments) else {
                                    self.skipped += 1;
                                    return;
                                };
                                let mut hits = Vec::new();
                                if let Some(cmd) = args.get("cmd").and_then(Value::as_str) {
                                    read_skills(cmd, |n, f| hits.push((n.to_string(), f.to_string())));
                                }
                                if let Some(cmd_v) = args.get("command") {
                                    if let Some(single) = cmd_v.as_str() {
                                        read_skills(single, |n, f| hits.push((n.to_string(), f.to_string())));
                                    } else if let Some(arr) = cmd_v.as_array() {
                                        let joined: Vec<&str> = arr.iter().filter_map(Value::as_str).collect();
                                        read_skills(&joined.join(" "), |n, f| hits.push((n.to_string(), f.to_string())));
                                    }
                                }
                                for (n, f) in hits {
                                    self.record(CODEX, &n, "文件读取", timestamp, call_id, &f);
                                }
                            }
                            "read_file" | "Read" => {
                                if let Ok(args) = serde_json::from_str::<Value>(arguments) {
                                    let p1 = args.get("path").and_then(Value::as_str).unwrap_or("");
                                    let p2 = args.get("file_path").and_then(Value::as_str).unwrap_or("");
                                    let mut hits = Vec::new();
                                    read_skills(&format!("cat {p1} {p2}"), |n, f| hits.push((n.to_string(), f.to_string())));
                                    for (n, f) in hits {
                                        self.record(CODEX, &n, "文件读取", timestamp, call_id, &f);
                                    }
                                }
                            }
                            _ => {}
                        }
                    }
                    "custom_tool_call" => {
                        if p.get("name").and_then(Value::as_str) != Some("exec") {
                            return;
                        }
                        let input = p.get("input").and_then(Value::as_str).unwrap_or("");
                        if !input.contains("exec_command") {
                            return;
                        }
                        let mut hits = Vec::new();
                        for cap in quoted_cmd_re().captures_iter(input) {
                            let raw = format!(
                                "{}{}{}",
                                cap.get(1).map(|m| m.as_str()).unwrap_or(""),
                                cap.get(2).map(|m| m.as_str()).unwrap_or(""),
                                cap.get(3).map(|m| m.as_str()).unwrap_or(""),
                            );
                            read_skills(&unescape_command(&raw), |n, f| hits.push((n.to_string(), f.to_string())));
                        }
                        for (n, f) in hits {
                            self.record(CODEX, &n, "文件读取", timestamp, call_id, &f);
                        }
                    }
                    _ => {}
                }
            }
            _ => {}
        }
    }

    fn parse_claude(&mut self, line: &str) {
        #[derive(Deserialize)]
        struct ClaudeRow {
            #[serde(default, rename = "type")]
            row_type: String,
            #[serde(default)]
            timestamp: String,
            #[serde(default, rename = "sessionId")]
            session_id: String,
            #[serde(default)]
            uuid: String,
            #[serde(default)]
            cwd: String,
            #[serde(default, rename = "attributionSkill")]
            attribution_skill: String,
            #[serde(default, rename = "agentId")]
            agent_id: String,
            #[serde(default, rename = "customTitle")]
            custom_title: String,
            #[serde(default, rename = "aiTitle")]
            ai_title: String,
            #[serde(default, rename = "isMeta")]
            is_meta: bool,
            #[serde(default)]
            message: Option<Value>,
        }
        let Ok(row) = serde_json::from_str::<ClaudeRow>(line) else {
            self.skipped += 1;
            return;
        };
        if row.row_type == "custom-title" {
            self.named = true;
            self.title = short_title(&row.custom_title);
            return;
        }
        if row.row_type == "ai-title" && !row.ai_title.is_empty() && !self.named {
            self.title = short_title(&row.ai_title);
            return;
        }
        if row.row_type != "user" && row.row_type != "assistant" {
            return;
        }
        if !row.session_id.is_empty() {
            self.session = row.session_id;
        }
        if !row.cwd.is_empty() {
            self.directory = row.cwd.clone();
            self.project = project_name(&row.cwd);
        }
        let Some(content) = row.message.as_ref().and_then(|m| m.get("content")) else {
            return;
        };
        let mut text = String::new();
        let mut blocks: Vec<&Value> = Vec::new();
        if let Some(arr) = content.as_array() {
            for b in arr {
                if b.get("type").and_then(Value::as_str) == Some("tool_result") && row.row_type == "user" {
                    return;
                }
                if b.get("type").and_then(Value::as_str) == Some("text") && text.is_empty() {
                    if let Some(t) = b.get("text").and_then(Value::as_str) {
                        text = t.to_string();
                    }
                }
                blocks.push(b);
            }
        } else if let Some(s) = content.as_str() {
            text = s.to_string();
        } else {
            return;
        }
        if row.row_type == "user" {
            if row.is_meta || text.is_empty() {
                return;
            }
            let id = if !row.uuid.is_empty() {
                row.uuid.clone()
            } else {
                format!("{}/{}/{}", self.session, row.agent_id, row.timestamp)
            };
            if self.title.is_empty() && !text.starts_with('<') {
                self.title = short_title(&text);
            }
            self.turn = id;
            let trimmed = text.trim();
            if trimmed.contains("<command-message>") {
                if let Some(cap) = command_tag_re().captures(trimmed) {
                    let n = cap.get(1).map(|m| m.as_str()).unwrap_or("");
                    self.record(CLAUDE, n, "斜杠命令", &row.timestamp, &row.uuid, "");
                }
            }
            return;
        }
        for b in blocks {
            if b.get("type").and_then(Value::as_str) == Some("tool_use")
                && b.get("name").and_then(Value::as_str) == Some("Skill")
            {
                let skill = b
                    .get("input")
                    .and_then(|i| i.get("skill"))
                    .and_then(Value::as_str)
                    .unwrap_or("");
                let id = b.get("id").and_then(Value::as_str).unwrap_or("");
                self.record(CLAUDE, skill, "Skill 调用", &row.timestamp, id, "");
            }
        }
        if !row.attribution_skill.is_empty() {
            self.record(CLAUDE, &row.attribution_skill, "归属记录", &row.timestamp, &row.uuid, "");
        }
    }

    fn parse_antigravity(&mut self, line: &str) {
        let Ok(row) = serde_json::from_str::<Value>(line) else {
            self.skipped += 1;
            return;
        };
        let row_type = row.get("type").and_then(Value::as_str).unwrap_or("");
        let step = row.get("step_index").and_then(Value::as_i64).unwrap_or(0);
        let at = row.get("created_at").and_then(Value::as_str).unwrap_or("");
        match row_type {
            "USER_INPUT" => {
                self.turn = format!("{}/{step}/{at}", self.session);
                if self.title.is_empty() {
                    let mut text = row.get("content").and_then(Value::as_str).unwrap_or("");
                    if let Some((_, rest)) = text.split_once("<USER_REQUEST>") {
                        text = rest.split_once("</USER_REQUEST>").map(|(a, _)| a).unwrap_or(rest);
                    }
                    self.title = short_title(text.trim());
                }
            }
            "PLANNER_RESPONSE" => {
                let status = row.get("status").and_then(Value::as_str).unwrap_or("");
                if !status.is_empty() && status != "DONE" {
                    return;
                }
                if let Some(calls) = row.get("tool_calls").and_then(Value::as_array) {
                    let mut hits = Vec::new();
                    for call in calls {
                        let name = call.get("name").and_then(Value::as_str).unwrap_or("");
                        let args = call.get("args");
                        match name {
                            "read_file" | "view_file" => {
                                let raw = args
                                    .and_then(|a| a.get("path").or_else(|| a.get("Path")).or_else(|| a.get("absolute_path")).or_else(|| a.get("AbsolutePath")))
                                    .and_then(Value::as_str)
                                    .unwrap_or("");
                                let normalized = raw.replace('\\', "/");
                                if normalized.to_lowercase().ends_with("/skill.md")
                                    && skill_file_re().is_match(&normalized)
                                {
                                    if let Some(skill) = normalized
                                        .rsplit('/')
                                        .nth(1)
                                    {
                                        hits.push((skill.to_string(), normalized));
                                    }
                                }
                            }
                            "run_command" => {
                                let cmd = args
                                    .and_then(|a| a.get("command_line").or_else(|| a.get("CommandLine")))
                                    .and_then(Value::as_str)
                                    .unwrap_or("");
                                read_skills(cmd, |n, f| hits.push((n.to_string(), f.to_string())));
                            }
                            _ => {}
                        }
                    }
                    for (n, f) in hits {
                        self.record(ANTIGRAVITY, &n, "文件读取", at, "", &f);
                    }
                }
            }
            _ => {}
        }
    }
}

pub fn parse_stream<R: Read>(reader: R, agent: &str, logical_path: &Path) -> std::io::Result<Transcript> {
    let mut t = Transcript::default();
    let filename = logical_path.to_string_lossy().into_owned();
    if agent == ANTIGRAVITY {
        t.session = logical_path
            .parent()
            .and_then(Path::parent)
            .and_then(Path::parent)
            .and_then(Path::file_name)
            .map(|s| s.to_string_lossy().into_owned())
            .unwrap_or_else(|| filename.clone());
    } else {
        t.session = filename.clone();
    }
    t.turn = format!("{}/initial", t.session);

    let mut br = BufReader::with_capacity(64 << 10, reader);
    let mut buf = Vec::new();
    const MAX_LINE: usize = 64 << 20;
    loop {
        buf.clear();
        let n = br.read_until(b'\n', &mut buf)?;
        if n == 0 {
            break;
        }
        if buf.len() > MAX_LINE {
            t.skipped += 1;
            continue;
        }
        let Ok(raw) = std::str::from_utf8(&buf) else {
            t.skipped += 1;
            continue;
        };
        let line = raw.trim();
        if line.is_empty() {
            continue;
        }
        if agent == CODEX && !t.has_valid_row && serde_json::from_str::<serde::de::IgnoredAny>(line).is_ok() {
            t.has_valid_row = true;
        }
        match agent {
            CODEX => t.parse_codex(line),
            CLAUDE => t.parse_claude(line),
            ANTIGRAVITY => t.parse_antigravity(line),
            _ => {}
        }
    }
    t.turn.clear();
    t.directory.clear();
    t.project.clear();
    Ok(t)
}

pub fn compressed_log(path: &Path) -> bool {
    path.to_string_lossy().to_lowercase().ends_with(".jsonl.zst")
}
