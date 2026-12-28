use crate::config;
use crate::owned;
use crate::security;
use crate::stats::Tracker;
use crate::types::{Filter, Preferences};
use serde_json::{json, Value};
use std::collections::{HashMap, VecDeque};
use std::io::{self, BufRead, Write};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{mpsc, Arc};
use std::thread;

const MAX_REQUEST_BYTES: usize = 4 << 20;
const MAX_COPY_BYTES: usize = 1024 * 1024;

struct Request {
    id: String,
    method: String,
    args: Vec<Value>,
}

struct Response {
    id: String,
    value: Value,
    error: Option<String>,
}

impl Response {
    fn ok(id: String, value: Value) -> Self {
        Self { id, value, error: None }
    }
    fn err(id: String, error: String) -> Self {
        Self { id, value: Value::Null, error: Some(error) }
    }
    fn write_to(&self, out: &mut impl Write) -> io::Result<()> {
        let payload = match &self.error {
            Some(err) => json!({ "protocol": 2, "id": self.id, "error": err }),
            None => json!({ "protocol": 2, "id": self.id, "value": self.value }),
        };
        serde_json::to_writer(&mut *out, &payload).map_err(|e| io::Error::new(io::ErrorKind::Other, e))?;
        out.write_all(b"\n")?;
        out.flush()
    }
}

fn parse_arg<T: serde::de::DeserializeOwned>(args: &[Value], idx: usize) -> Option<T> {
    let val = args.get(idx)?;
    if val.is_null() {
        return None;
    }
    serde_json::from_value(val.clone()).ok()
}

pub fn dispatch_sync(tracker: &Arc<Tracker>, method: &str, args: &[Value], cancel: &Arc<AtomicBool>) -> Result<Value, String> {
    match method {
        "$hello" => {
            if !args.is_empty() { return Err("invalid request".into()); }
            Ok(json!({ "protocol": 2, "id": "skill-stats" }))
        }
        "$status" => {
            if !args.is_empty() { return Err("invalid request".into()); }
            Ok(json!({ "protocol": 2, "clients": 1, "busy": false }))
        }
        "OwnedBinding" => {
            if !args.is_empty() { return Err("invalid request".into()); }
            let repo = owned::owned_binding()?;
            serde_json::to_value(repo).map_err(|e| e.to_string())
        }
        "BindOwnedRepository" => {
            if args.len() != 1 { return Err("invalid request".into()); }
            let repo: String = parse_arg(args, 0).ok_or_else(|| "invalid request".to_string())?;
            let snap = owned::bind_owned_repository(&repo)?;
            serde_json::to_value(snap).map_err(|e| e.to_string())
        }
        "RefreshOwnedRepository" => {
            if !args.is_empty() { return Err("invalid request".into()); }
            let snap = owned::refresh_owned_repository()?;
            serde_json::to_value(snap).map_err(|e| e.to_string())
        }
        "Inventory" => {
            let project = if args.is_empty() {
                String::new()
            } else if args.len() == 1 {
                parse_arg::<String>(args, 0).ok_or_else(|| "invalid request".to_string())?
            } else {
                return Err("invalid request".into());
            };
            let report = tracker.inventory_with_cancel(&project, cancel);
            serde_json::to_value(report).map_err(|e| e.to_string())
        }
        "SecurityAudit" => {
            let project = if args.is_empty() {
                String::new()
            } else if args.len() == 1 {
                parse_arg::<String>(args, 0).ok_or_else(|| "invalid request".to_string())?
            } else {
                return Err("invalid request".into());
            };
            let report = security::security_audit(tracker, &project, cancel);
            serde_json::to_value(report).map_err(|e| e.to_string())
        }
        "InventoryPreview" => {
            if args.len() != 1 { return Err("invalid request".into()); }
            let id: String = parse_arg(args, 0).ok_or_else(|| "invalid request".to_string())?;
            serde_json::to_value(tracker.inventory_preview(&id)).map_err(|e| e.to_string())
        }
        "InventoryDiff" => {
            if args.len() != 2 { return Err("invalid request".into()); }
            let a: String = parse_arg(args, 0).ok_or_else(|| "invalid request".to_string())?;
            let b: String = parse_arg(args, 1).ok_or_else(|| "invalid request".to_string())?;
            serde_json::to_value(tracker.inventory_diff(&a, &b)).map_err(|e| e.to_string())
        }
        "LoadSettings" => {
            let (a, b) = if args.is_empty() {
                (String::new(), String::new())
            } else if args.len() == 2 {
                (
                    parse_arg(args, 0).ok_or_else(|| "invalid request".to_string())?,
                    parse_arg(args, 1).ok_or_else(|| "invalid request".to_string())?,
                )
            } else {
                return Err("invalid request".into());
            };
            let p = config::load_settings(&a, &b)?;
            serde_json::to_value(p).map_err(|e| e.to_string())
        }
        "SaveSettings" => {
            if args.len() != 1 { return Err("invalid request".into()); }
            let p: Preferences = parse_arg(args, 0).ok_or_else(|| "invalid request".to_string())?;
            config::save_settings(&p)?;
            Ok(Value::Null)
        }
        "Scan" => {
            if args.len() != 2 && args.len() != 3 { return Err("invalid request".into()); }
            let a: String = parse_arg(args, 0).ok_or_else(|| "invalid request".to_string())?;
            let b: String = parse_arg(args, 1).ok_or_else(|| "invalid request".to_string())?;
            let c: String = if args.len() == 3 {
                parse_arg(args, 2).ok_or_else(|| "invalid request".to_string())?
            } else {
                String::new()
            };
            let report = tracker.scan_with_cancel(&a, &b, &c, cancel);
            serde_json::to_value(report).map_err(|e| e.to_string())
        }
        "GetStats" => {
            if args.len() != 1 { return Err("invalid request".into()); }
            let f: Filter = parse_arg(args, 0).ok_or_else(|| "invalid request".to_string())?;
            serde_json::to_value(tracker.get_stats(&f)).map_err(|e| e.to_string())
        }
        "GetHistory" => {
            if args.len() != 2 { return Err("invalid request".into()); }
            let f: Filter = parse_arg(args, 0).ok_or_else(|| "invalid request".to_string())?;
            let skill: String = parse_arg(args, 1).ok_or_else(|| "invalid request".to_string())?;
            serde_json::to_value(tracker.get_history(&f, &skill)).map_err(|e| e.to_string())
        }
        "ResolveSession" => {
            if args.len() != 3 { return Err("invalid request".into()); }
            let f: Filter = parse_arg(args, 0).ok_or_else(|| "invalid request".to_string())?;
            let skill: String = parse_arg(args, 1).ok_or_else(|| "invalid request".to_string())?;
            let index: i64 = parse_arg(args, 2).ok_or_else(|| "invalid request".to_string())?;
            if index >= 0 {
                let rows = tracker.get_history(&f, &skill);
                if let Some(row) = rows.get(index as usize) {
                    if is_valid_session_id(&row.session) {
                        return Ok(json!(row.session));
                    }
                }
            }
            Err("invalid request".into())
        }
        "Preview" => {
            if args.len() != 2 { return Err("invalid request".into()); }
            let f: Filter = parse_arg(args, 0).ok_or_else(|| "invalid request".to_string())?;
            let skill: String = parse_arg(args, 1).ok_or_else(|| "invalid request".to_string())?;
            serde_json::to_value(tracker.preview(&f, &skill)).map_err(|e| e.to_string())
        }
        "CancelInventory" | "CancelScan" => {
            if !args.is_empty() { return Err("invalid request".into()); }
            // Active cancellations are intercepted concurrently in serve_stdio.
            let was_active = cancel.load(Ordering::SeqCst);
            if was_active {
                cancel.store(true, Ordering::SeqCst);
            }
            Ok(json!(was_active))
        }
        "CopyText" => {
            if args.len() != 1 { return Err("invalid request".into()); }
            // Handled via reverse host action "copy" in serve_stdio.
            let _text: String = parse_arg(args, 0).ok_or_else(|| "复制内容无效或过大".to_string())?;
            Err("host unavailable".into())
        }
        _ => Err("invalid request".into()),
    }
}

fn is_valid_session_id(s: &str) -> bool {
    !s.is_empty()
        && s.len() <= 128
        && s.bytes()
            .all(|b| b.is_ascii_alphanumeric() || b == b'_' || b == b'-')
}

enum Event {
    Req(Request),
    ActionReply {
        id: String,
        value: Value,
        error: Option<String>,
    },
    Done(Response),
    Eof,
}

fn write_action(out: &mut impl Write, id: &str, action: &str, value: Value) -> io::Result<()> {
    let payload = json!({ "protocol": 2, "id": id, "action": action, "value": value });
    serde_json::to_writer(&mut *out, &payload).map_err(|e| io::Error::new(io::ErrorKind::Other, e))?;
    out.write_all(b"\n")?;
    out.flush()
}

pub fn serve_stdio() -> Result<(), String> {
    let tracker = Arc::new(Tracker::new());
    let (ev_tx, ev_rx) = mpsc::channel::<Event>();

    let reader_tx = ev_tx.clone();
    thread::spawn(move || {
        let stdin = io::stdin();
        let mut lock = stdin.lock();
        let mut line = String::new();
        loop {
            line.clear();
            let n = match lock.read_line(&mut line) {
                Ok(n) => n,
                Err(_) => break,
            };
            if n == 0 {
                break;
            }
            if line.len() > MAX_REQUEST_BYTES {
                let _ = reader_tx.send(Event::Req(Request {
                    id: String::new(),
                    method: String::new(),
                    args: vec![],
                }));
                continue;
            }
            let ev = match serde_json::from_str::<Value>(&line) {
                Ok(v) => {
                    let id = v.get("id").and_then(Value::as_str).unwrap_or("").to_string();
                    if let Some(method) = v.get("method").and_then(Value::as_str) {
                        let args = v
                            .get("args")
                            .and_then(Value::as_array)
                            .cloned()
                            .unwrap_or_default();
                        Event::Req(Request {
                            id,
                            method: method.to_string(),
                            args,
                        })
                    } else if !id.is_empty() && (v.get("value").is_some() || v.get("error").is_some()) {
                        let error = v
                            .get("error")
                            .and_then(Value::as_str)
                            .filter(|s| !s.is_empty())
                            .map(str::to_string);
                        let value = v.get("value").cloned().unwrap_or(Value::Null);
                        Event::ActionReply { id, value, error }
                    } else {
                        Event::Req(Request {
                            id,
                            method: String::new(),
                            args: vec![],
                        })
                    }
                }
                Err(_) => Event::Req(Request {
                    id: String::new(),
                    method: String::new(),
                    args: vec![],
                }),
            };
            if reader_tx.send(ev).is_err() {
                return;
            }
        }
        let _ = reader_tx.send(Event::Eof);
    });

    let mut stdout = io::BufWriter::new(io::stdout().lock());
    let mut pending: VecDeque<Request> = VecDeque::new();
    let mut pending_actions: HashMap<String, String> = HashMap::new();
    let mut next_action_id: u64 = 0;
    let mut active_cancel: Option<(String, Arc<AtomicBool>)> = None;
    let mut eof = false;

    loop {
        if active_cancel.is_none() {
            if let Some(req) = pending.pop_front() {
                handle_request(req, &tracker, &ev_tx, &mut stdout, &mut active_cancel)?;
                continue;
            }
            if eof {
                break;
            }
        }
        match ev_rx.recv() {
            Ok(Event::Done(resp)) => {
                active_cancel = None;
                resp.write_to(&mut stdout).map_err(|e| e.to_string())?;
            }
            Ok(Event::ActionReply { id, value, error }) => {
                if let Some(req_id) = pending_actions.remove(&id) {
                    let resp = match error {
                        Some(err) => Response::err(req_id, err),
                        None => Response::ok(req_id, value),
                    };
                    resp.write_to(&mut stdout).map_err(|e| e.to_string())?;
                }
            }
            Ok(Event::Eof) => {
                eof = true;
                for (_, req_id) in pending_actions.drain() {
                    Response::err(req_id, "host unavailable".into())
                        .write_to(&mut stdout)
                        .map_err(|e| e.to_string())?;
                }
                if active_cancel.is_none() && pending.is_empty() {
                    break;
                }
            }
            Ok(Event::Req(req)) => {
                if (req.method == "CancelInventory" || req.method == "CancelScan") && req.args.is_empty() {
                    let matched = match &active_cancel {
                        Some((cancel_method, flag)) if *cancel_method == req.method => {
                            flag.store(true, Ordering::SeqCst);
                            true
                        }
                        _ => false,
                    };
                    Response::ok(req.id, json!(matched))
                        .write_to(&mut stdout)
                        .map_err(|e| e.to_string())?;
                    continue;
                }
                if req.method == "CopyText" {
                    if req.id.is_empty() {
                        Response::err(req.id, "invalid request".into())
                            .write_to(&mut stdout)
                            .map_err(|e| e.to_string())?;
                        continue;
                    }
                    let Some(text) = (req.args.len() == 1)
                        .then(|| req.args[0].as_str())
                        .flatten()
                        .filter(|s| s.len() <= MAX_COPY_BYTES)
                    else {
                        Response::err(req.id, "复制内容无效或过大".into())
                            .write_to(&mut stdout)
                            .map_err(|e| e.to_string())?;
                        continue;
                    };
                    next_action_id += 1;
                    let act_id = format!("action-{next_action_id}");
                    pending_actions.insert(act_id.clone(), req.id);
                    write_action(&mut stdout, &act_id, "copy", json!(text))
                        .map_err(|e| e.to_string())?;
                    continue;
                }
                if active_cancel.is_some() {
                    pending.push_back(req);
                    continue;
                }
                handle_request(req, &tracker, &ev_tx, &mut stdout, &mut active_cancel)?;
            }
            Err(_) => break,
        }
    }
    Ok(())
}

fn handle_request(
    req: Request,
    tracker: &Arc<Tracker>,
    ev_tx: &mpsc::Sender<Event>,
    stdout: &mut impl Write,
    active_cancel: &mut Option<(String, Arc<AtomicBool>)>,
) -> Result<(), String> {
    if req.id.is_empty() {
        return Response::err(req.id, "invalid request".into())
            .write_to(stdout)
            .map_err(|e| e.to_string());
    }
    if req.method == "Inventory" || req.method == "Scan" {
        let cancel_method = format!("Cancel{}", req.method);
        let flag = Arc::new(AtomicBool::new(false));
        *active_cancel = Some((cancel_method, flag.clone()));
        let t = tracker.clone();
        let tx = ev_tx.clone();
        thread::spawn(move || {
            let resp = match dispatch_sync(&t, &req.method, &req.args, &flag) {
                Ok(v) => Response::ok(req.id, v),
                Err(e) => Response::err(req.id, e),
            };
            let _ = tx.send(Event::Done(resp));
        });
        return Ok(());
    }
    let dummy = Arc::new(AtomicBool::new(false));
    let resp = match dispatch_sync(tracker, &req.method, &req.args, &dummy) {
        Ok(v) => Response::ok(req.id, v),
        Err(e) => Response::err(req.id, e),
    };
    resp.write_to(stdout).map_err(|e| e.to_string())
}
