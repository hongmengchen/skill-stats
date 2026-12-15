const {Call} = window.desk ? {} : await import("/wails/runtime.js");

const $ = id => document.getElementById(id);
const invoke = window.desk?.invoke || ((method, ...args) => Call.ByName("main.Tracker." + method, ...args));
let prefs;
async function load() {
  prefs = await invoke("LoadSettings",localStorage.getItem("cx")||"",localStorage.getItem("cc")||"");
  if (!window.desk) document.documentElement.dataset.theme=prefs.Theme;
}
if (window.desk) {
  document.querySelector(".updates").hidden = true;
  $("theme").parentElement.hidden=true;
}
const number = n => n.toLocaleString("zh-CN");
function day(date) {
  return [date.getFullYear(), date.getMonth()+1, date.getDate()]
    .map(n => String(n).padStart(2, "0")).join("-");
}
function stamp(value) {
  const date = new Date(value);
  return day(date) + "  " + date.toTimeString().slice(0,8);
}
function node(tag, text, cls) {
  const el = document.createElement(tag);
  el.textContent = text;
  if (cls) el.className = cls;
  return el;
}

let agent = "", selected = "", ranks = [], filter;
let reports = "", generation = 0, historyID = 0;
function notice(message) {
  $("notice").textContent = message;
  $("notice").hidden = !message;
}
function error(err) {
  notice("读取失败，请检查目录后刷新。" + String(err));
}

function getFilter() {
  const period = $("period").value;
  const today = new Date();
  const first = new Date(today);
  if (period === "custom") {
    if (!$("start").value || !$("end").value || $("start").value > $("end").value) return null;
    return { Agent: agent, Start: $("start").value, End: $("end").value };
  }
  first.setDate(today.getDate() - Number(period) + 1);
  return { Agent: agent, Start: period === "0" ? "" : day(first), End: day(today) };
}

async function update() {
  const id = ++generation;
  const query = getFilter();
  if(query)query.Project=$("project").value.trim();
  notice(query ? reports : "请选择有效的日期范围，开始日期应早于或等于结束日期。");
  try {
    const stats = query ? await invoke("GetStats", query) : { Total:0, Days:0, Ranks:[] };
    if (id !== generation) return;
    filter = query;
    ranks = stats.Ranks;
    $("total").textContent = number(stats.Total);
    $("skills").textContent = number(ranks.length);
    $("days").textContent = number(stats.Days);
    renderRanking();
  } catch (err) { error(err); }
}

function renderRanking() {
  const search = $("search").value.trim().toLowerCase();
  const list = $("ranking");
  list.replaceChildren();
  const visible = ranks.filter(r => r.Skill.toLowerCase().includes(search));
  const active = visible.find(r => r.Skill === selected) || visible[0];
  $("blank").hidden = !!active;
  $("details").hidden = !active;
  if (!active) {
    ++historyID;
    $("blank").textContent = ranks.length ? "没有匹配的 Skill" : "当前范围内没有使用记录";
    list.append(node("p", ranks.length ? "请尝试其他关键词" : "请检查时间范围或数据目录", "hint"));
    return;
  }
  for (const [i, rank] of visible.entries()) {
    const button = node("button", "", "row");
    button.title = rank.Skill;
    button.setAttribute("aria-pressed", rank === active);
    const meter = node("span", "", "meter");
    const bar = node("i", "");
    bar.style.width = (rank.Count / ranks[0].Count * 100) + "%";
    meter.append(bar);
    button.append(node("small",i+1), node("span",rank.Skill,"label"), meter, node("b",number(rank.Count)));
    button.onclick = () => showDetail(rank, button);
    list.append(button);
  }
  const current = list.querySelector('[aria-pressed="true"]');
  current.scrollIntoView({block:"nearest"});
  showDetail(active, current);
}

async function showDetail(rank, button) {
  const id = ++historyID;
  $("ranking").querySelector('[aria-pressed="true"]')?.setAttribute("aria-pressed",false);
  button.setAttribute("aria-pressed",true);
  selected = rank.Skill;
  $("name").textContent = $("name").title = selected;
  $("last").textContent = "最近使用  " + stamp(rank.Last);
  $("count").textContent = number(rank.Count);
  $("codex").textContent = number(rank.Codex);
  $("claude").textContent = number(rank.Claude);
  const list = $("history");
  list.replaceChildren();
  list.scrollTop = 0;
  try {
    const rows = await invoke("GetHistory",filter,selected);
    if (id !== historyID) return;
    let offset = 0;
    function more() {
      const fragment = document.createDocumentFragment();
      for (const [i,row] of rows.slice(offset,offset+100).entries()) {
        const index=offset+i;
        const entry = node("div","","entry");
        const source = node("span",row.Agent);
        source.prepend(node("i","",row.Agent === "Codex" ? "codex" : "claude"));
        const project = node("small",row.Project || "—","label");
        project.title = row.Project;
        if(window.desk?.route){
          project.style.cursor="pointer";project.tabIndex=0;
          project.title+=" · 查看会话";
          project.onclick=()=>invoke("ResolveSession",filter,selected,index).then(id=>window.desk.route("session",{id,agent:row.Agent==="Codex"?"codex":"claude"})).catch(error)
          project.onkeydown=e=>{if(e.key==="Enter")project.click()}
        }
        entry.append(node("time",stamp(row.At)),source,project,node("small",row.Source));
        fragment.append(entry);
      }
      offset += 100;
      if (offset < rows.length) {
        const next = node("button","加载更多","next");
        next.onclick = () => { next.remove(); more(); };
        fragment.append(next);
      }
      list.append(fragment);
    }
    more();
  } catch (err) { if (id === historyID) error(err); }
}

async function scan() {
  $("refresh").disabled = $("settings").disabled = true;
  $("status").textContent = "正在扫描本地会话…";
  try {
    await load();
    const report = await invoke("Scan",prefs.Codex,prefs.Claude);
    const messages = report.Missing.map(name => name + " 未找到日志目录");
    if (report.Failed) messages.push(report.Failed + " 个文件或目录读取失败");
    if (report.Skipped) messages.push("跳过 " + report.Skipped + " 条异常记录");
    reports = messages.join(" · ");
    $("status").textContent = "已扫描 " + number(report.Sessions) + " 个会话 · 更新于 " + new Date().toTimeString().slice(0,8);
    await update();
  } catch (err) {
    $("status").textContent = "扫描失败";
    $("blank").textContent = "请检查数据目录";
    error(err);
  } finally { $("refresh").disabled = $("settings").disabled = false; }
}

$("agents").onclick = e => {
  if (!e.target.matches("button")) return;
  agent = e.target.dataset.agent;
  for (const button of $("agents").children) button.setAttribute("aria-pressed",button === e.target);
  update();
};
$("period").onchange = () => {
  $("dates").hidden = $("period").value !== "custom";
  if (!$("dates").hidden && !$("start").value) {
    $("start").value = filter?.Start || day(new Date());
    $("end").value = filter?.End || day(new Date());
  }
  update();
};
$("start").onchange = $("end").onchange = update;
$("search").oninput = renderRanking;
$("refresh").onclick = scan;
const updater = (method, ...args) => Call.ByName("main.Updater." + method, ...args);
let available = "";
let installing = false;
$("config").oncancel = e => {
  if (installing) e.preventDefault();
};
$("check").onclick = async () => {
  const button = $("check");
  const status = $("updateStatus");
  button.disabled = true;
  try {
    if (available) {
      if (["cx","cc"].some(key => $(key).value.trim() !== (key==="cx"?prefs.Codex:prefs.Claude))) {
        status.textContent = "数据目录有未保存的修改，请先保存或取消修改再更新。";
        return;
      }
      installing = true;
      for (const control of $("paths").elements) control.disabled = true;
      status.textContent = "正在下载并校验 " + available + "，完成后将自动重启…";
      await updater("Install",available);
      return;
    }
    status.textContent = "正在检查 GitHub 发布版本…";
    available = await updater("Check");
    status.textContent = available
      ? "发现 " + available + "。更新后将重启应用，并在原目录保留旧版备份。"
      : "已是最新版本。";
    if (available) {
      button.textContent = "下载并重启";
      button.classList.add("primary");
    }
  } catch (err) {
    installing = false;
    for (const control of $("paths").elements) control.disabled = false;
    status.textContent = err.message || String(err);
    available = "";
    button.textContent = "重新检查";
    button.classList.remove("primary");
  } finally { button.disabled = installing; }
};
$("settings").onclick = async () => {
  try { await load(); } catch(err) { error(err); return; }
  $("cx").value=prefs.Codex;
  $("cc").value=prefs.Claude;
  $("theme").value=prefs.Theme||"system";
  if (!window.desk) updater("Version").then(v => $("version").textContent = v).catch(error);
  $("config").showModal();
};
$("cancel").onclick = () => $("config").close();
$("paths").onsubmit = async e => {
  e.preventDefault();
  try {
    await invoke("SaveSettings",{Codex:$("cx").value.trim(),Claude:$("cc").value.trim(),Theme:$("theme").value});
  } catch(err) { alert(String(err)); return; }
  $("config").close();
  scan();
};
scan();

const panels=document.querySelector(".panels");
const grip=node("div","");
grip.tabIndex=0;
grip.setAttribute("aria-orientation","vertical");
grip.setAttribute("aria-valuemin","34");
grip.setAttribute("aria-valuemax","58");
grip.setAttribute("role","separator");
grip.setAttribute("aria-label","调整排行宽度");
grip.style.cssText="position:absolute;top:0;bottom:0;width:10px;cursor:col-resize;left:calc(var(--split,42%) - 5px)";
panels.append(grip);
function resize(n){
  const percent=Math.max(34,Math.min(58,n));
  grip.setAttribute("aria-valuenow", Math.round(percent));
  panels.style.setProperty("--split",percent+"%");
  localStorage.setItem("skillSplit",percent);
}
resize(+localStorage.getItem("skillSplit")||42);
grip.onpointerdown=e=>grip.setPointerCapture(e.pointerId);
grip.onpointermove=e=>{if(grip.hasPointerCapture(e.pointerId))resize(100*(e.clientX-panels.getBoundingClientRect().left)/panels.clientWidth)};
grip.onkeydown=e=>{if(["ArrowLeft","ArrowRight"].includes(e.key))resize(+localStorage.getItem("skillSplit")+(e.key==="ArrowLeft"?-2:2))};

$("project").oninput=update;
window.desk?.on?.("project",ctx=>{$("project").value=ctx.project||"";update()});
