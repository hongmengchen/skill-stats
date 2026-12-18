// Local paths only. A partially typed ranking filter must never expand the scan.
export function isRoot(value) {
  if (value.startsWith("\\")) return false;
  const path = value.replaceAll("\\", "/");
  return /^(?:[A-Za-z]:)?\/[^/]/.test(path)
    && !/[<>:"|?*\u0000-\u001f]/.test(path.replace(/^[A-Za-z]:/, ""))
    && !path.split("/").some(part => part === "." || part === "..");
}

const unknown = "未知";
const summaryText = new Map([
  ["managers","多个更新工具"], ["conflict","来源冲突"], ["alias","已改名"],
  ["multiple-sources","同名多来源"], ["duplicate","多个可见副本"], ["potential","潜在冲突"],
  ["reference-missing","引用缺失"], ["reference-cross","跨来源引用"], ["reference-unknown","引用未核验"],
  ["pending","待拉取"], ["missing","文件不完整"], ["permission","权限不足"], ["unverified","未核验"],
]);
const scopes = new Map([["global","全局"], ["project","项目"], ["library","个人库"]]);
const base = path => path?.split(/[\\/]/).filter(Boolean).at(-1);
const unique = list => [...new Set(list.filter(Boolean))];
const sources = item => item.Sources || [];
const entries = item => item.Entries || [];
const names = item => [item.Name, item.Original, ...entries(item).map(e => base(e.Path))]
  .filter(Boolean).map(s => s.toLowerCase());
const repos = item => unique(sources(item).map(s => s.Repo)).join(" / ");
const origins = item => unique(sources(item).map(s => s.Origin)).join("、");
const managers = item => unique([...(item.Manager || unknown).split("、"), ...sources(item).map(s => s.Manager)]);
const scopeLabel = item => item.Project && item.Scope === "project"
  ? base(item.Project) : scopes.get(item.Scope) || unknown;

function recent(item, stamp) {
  if (!item.Last || !Number.isFinite(Date.parse(item.Last))) return "暂无可识别记录";
  return stamp(item.Last).replace(/\s+/, " ").slice(0,16);
}

function issues(item) {
  const warnings = (item.Issues || []).map(issue => issue.Message || issue.Code);
  if (item.Ambiguous && !warnings.some(s => s.includes("归属"))) {
    warnings.push("同名记录归属不确定，请核对会话中的实际路径。");
  }
  if (!item.Present && !warnings.length) warnings.push("未找到可读取的副本，请检查安装目录与入口。");
  return warnings;
}

export function createInventory({$, invoke, node, stamp, number, preview, updateControls}) {
  const lookup = $("lookup"), agent = $("agent-filter"), scope = $("scope-filter");
  const manager = $("manager-filter"), only = $("issues-only"), list = $("installations");
  const facts = $("facts"), empty = $("inv-empty"), status = $("inv-status");
  let report, project, selectedID, exact = "", busy = false, request = 0;
  const items = () => report?.Items || [];
  const root = () => {
    const value = $("project").value.trim();
    return isRoot(value) ? value : "";
  };

  function message(text) {
    $("scan-message").hidden = !text;
    $("scan-message").textContent = text;
  }

  function options(select, values) {
    const value = select.value;
    select.replaceChildren(select.options[0]);
    for (const [id,label] of values) select.add(new Option(label, id));
    select.value = value;
    if (select.selectedIndex < 0) select.selectedIndex = 0;
  }

  function populate() {
    const all = items();
    const agents = unique(all.flatMap(i => entries(i).map(e => e.Agent))).sort();
    const projects = unique(all.flatMap(i => [i,...entries(i)].filter(e => e.Scope === "project").map(e => e.Project))).sort();
    options(agent, agents.map(a => [a,a]));
    options(manager, unique(all.flatMap(managers)).sort().map(m => [m,m]));
    options(scope, [...scopes, ...projects.map(p => [p,p])]);
    for (const key of ["Skills","Copies","Entrances","Historical"]) {
      $("inv-"+key.toLowerCase()).textContent = report ? number(report[key] || 0) : "—";
    }
    const diagnostics = $("diagnostics");
    const notes = report?.Diagnostics || [];
    diagnostics.hidden = !notes.length;
    diagnostics.open = notes.length > 0;
    diagnostics.querySelector("summary").textContent = "扫描提示 · " + notes.length;
    diagnostics.querySelector("ul").replaceChildren(...notes.map(issue => node("li", issue.Message || issue.Code)));
    render();
  }

  async function open(force = false) {
    const path = root();
    $("scan-root").textContent = $("scan-root").title = path ? "当前项目 · " + path :
      $("project").value.trim() ? "项目路径无效，使用设置范围" : "按设置范围扫描";
    if (busy) return;
    if (!force && report && project === path) { render(); return; }
    if (project !== path) invalidate();
    ++request;
    project = path;
    busy = true;
    $("cancel-scan").disabled = false;
    updateControls();
    $("inventory").setAttribute("aria-busy", "true");
    $("inventory").querySelector(".panels").inert = true;
    status.textContent = "扫描中…";
    if (!report) empty.textContent = "正在扫描本机技能…";
    message("正在扫描本机技能和 Agent 入口…");
    try {
      const result = await invoke("Inventory", path);
      if (path !== root()) return;
      if (result.Cancelled) {
        status.textContent = "扫描已取消";
        message((result.Diagnostics?.[0]?.Message || "扫描已取消。") + (report ? " 仍显示上次结果。" : " 点击刷新重试。"));
      } else {
        report = result;
        status.textContent = "扫描完成 · 更新于 " + new Date().toTimeString().slice(0,8);
        message("");
      }
    } catch {
      status.textContent = "扫描失败";
      message("无法读取技能库，请检查扫描设置和目录权限后刷新。" + (report ? " 仍显示上次结果。" : ""));
    } finally {
      busy = false;
      $("inventory").setAttribute("aria-busy", "false");
      $("inventory").querySelector(".panels").inert = false;
      updateControls();
      if (path !== root()) {
        invalidate();
        if (!$("inventory").hidden) open();
      } else populate();
    }
  }

  $("cancel-scan").onclick = async () => {
    const id = request;
    $("cancel-scan").disabled = true;
    message("正在取消扫描…");
    try {
      const cancelled = await invoke("CancelInventory");
      if (!cancelled && busy && id === request) message("扫描即将结束，正在等待结果…");
    } catch {
      if (busy && id === request) {
        message("取消失败，请重试或等待扫描结束。");
        $("cancel-scan").disabled = false;
      }
    }
  };

  function invalidate() {
    report = null;
    message("");
    status.textContent = "";
    populate();
  }

  function reset(name = "") {
    exact = name.toLowerCase();
    lookup.value = name;
    agent.value = scope.value = manager.value = "";
    only.checked = false;
    selectedID = "";
    list.scrollTop = 0;
  }
  $("reset-filters").onclick = () => { reset(); render(); lookup.focus(); };
  lookup.oninput = () => { exact = ""; render(); };
  agent.onchange = scope.onchange = manager.onchange = only.onchange = () => render();

  function matches(item, query) {
    if (only.checked && !issues(item).length) return false;
    if (manager.value && !managers(item).includes(manager.value)) return false;
    const inScope = e => !scope.value || scope.value === e.Scope || (e.Scope === "project" && scope.value === e.Project);
    if (agent.value ? !entries(item).some(e => e.Agent === agent.value && inScope(e))
                    : ![item,...entries(item)].some(inScope)) return false;
    if (exact) return names(item).some(n => n === exact || n === exact.split(":").at(-1));
    return !query || [...names(item), repos(item), item.Distribution, item.SafeSource]
      .some(s => s?.toLowerCase().includes(query));
  }

  function render() {
    const query = lookup.value.trim().toLowerCase();
    $("reset-filters").hidden = !(query || agent.value || scope.value || manager.value || only.checked);
    const visible = items().filter(item => matches(item, query));
    const active = visible.find(i => i.ID === selectedID) || (exact && visible.length > 1 ? null : visible[0]);
    $("matches").textContent = report ? (exact ? "同名匹配 · " : "") + visible.length + " 项" : "";
    list.replaceChildren();
    const groups = new Map();
    for (const item of visible) {
      const group = repos(item) || item.Distribution || "来源未知";
      if (!groups.has(group)) groups.set(group, []);
      groups.get(group).push(item);
    }
    for (const [key, group] of groups) {
      const heading = node("h3", "", "source-heading");
      const label = node("span", key, "label");
      label.title = key;
      heading.append(label, node("small", group.length));
      list.append(heading);
      for (const item of group) {
        const button = node("button", "", "installation-row");
        button.title = [item.Name, item.Directory, ...issues(item)].filter(Boolean).join("\n");
        button.setAttribute("aria-pressed", item === active);
        button.append(node("strong", item.Name || unknown, "label"));
        const warnings = issues(item);
        if (warnings.length) {
          const summary = summaryText.get(item.Issues?.[0]?.Code) || warnings[0].split(/[，。；：]/)[0];
          button.append(node("span", summary + (warnings.length > 1 ? " +" + (warnings.length-1) : ""), "warning label"));
        } else button.append(node("small", scopeLabel(item), "label"));
        const path = unique(sources(item).map(s => s.Path)).join(" / ");
        const origin = path || base(key);
        button.append(node("small", [item.Manager || unknown, origin, warnings.length ? scopeLabel(item) : ""].filter(Boolean).join(" · "), "label"),
          node("small", recent(item, stamp), "label"));
        button.onclick = () => {
          list.querySelector('[aria-pressed="true"]')?.setAttribute("aria-pressed", false);
          button.setAttribute("aria-pressed", true);
          detail(item);
        };
        list.append(button);
      }
    }
    facts.hidden = !active;
    empty.hidden = !!active;
    if (active) {
      detail(active);
      list.querySelector('[aria-pressed="true"]').scrollIntoView({block:"nearest"});
    } else {
      list.scrollTop = 0;
      facts.replaceChildren();
      empty.textContent = !report ? status.textContent || "等待扫描本机技能…" :
        visible.length ? "找到 " + visible.length + " 个同名候选，请从左侧选择要查看的副本。" :
        exact ? "未匹配到本机安装。历史记录可能来自其他目录或已移除的技能。" :
        items().length ? "没有符合条件的技能，请调整筛选。" :
        "扫描范围内未发现技能，请在设置中检查项目和个人技能仓库目录。";
      if (!visible.length && report) list.append(node("p",items().length ? "没有匹配项" : "未发现安装","hint"));
    }
  }

  function fields(rows) {
    const dl = node("dl", "");
    for (const [label,value] of rows) dl.append(node("dt", label), node("dd", value || unknown));
    return dl;
  }

  function action(label, click) {
    const button = node("button", label);
    button.onclick = click;
    return button;
  }

  function detail(item) {
    selectedID = item.ID;
    empty.hidden = true;
    facts.hidden = false;
    facts.scrollTop = 0;
    const title = node("div", "", "title-row");
    title.append(node("h2", item.Name || unknown));
    const aliases = new Set(names(item));
    const copies = items().filter(other => other.ID !== item.ID && other.Present &&
      names(other).some(n => aliases.has(n)));
    if (item.Present) {
      title.append(action("预览 SKILL.md", () => preview(item.Name, item.ID)));
      if (copies.length) title.append(action("对比副本", () => compare(item, copies)));
    }
    const last = recent(item, stamp);
    const usage = item.Count ? number(item.Count) + " 次使用 · 最近 " + last : last;
    const subtitle = node("small", [scopes.get(item.Scope) || unknown, base(item.Project), usage, "远端未检查"].filter(Boolean).join(" · "));
    subtitle.title = "按本机记录匹配，无法从当前文件推断历史版本。";
    const evidenceTypes = origins(item);
    const summary = fields([
      ["去哪里改", item.Maintenance || "未知，请先核对维护仓库"],
      ["通过谁更新", item.Manager],
      ["判断依据", evidenceTypes ? evidenceTypes + (item.Maintenance ? "" : " · 仅记录安装来源") : "未知，未找到来源记录"],
    ]);
    summary.className = "guidance";
    facts.replaceChildren(title, subtitle, summary);
    const warnings = issues(item);
    if (warnings.length) {
      const block = node("section", "", "advice");
      block.append(node("h3", "异常与建议 · " + warnings.length));
      for (const warning of warnings) block.append(node("p", warning));
      facts.append(block);
    }

    const sourceTitle = node("div", "", "title-row");
    sourceTitle.append(node("h3","来源与版本"));
    if (item.SafeSource && item.SafeSource !== unknown) {
      const copy = action("复制脱敏来源", async () => {
        try {
          await invoke("CopyText", item.SafeSource);
          copy.textContent = "已复制";
        } catch {
          copy.textContent = "复制失败";
          sourceTitle.after(node("p","请手动复制以下脱敏来源\n" + item.SafeSource,"manual-copy"));
          copy.disabled = true;
        }
        if (!copy.disabled) setTimeout(() => { copy.textContent = "复制脱敏来源"; }, 1800);
      });
      sourceTitle.append(copy);
    }
    facts.append(sourceTitle, fields([
      ["原名", item.Original],
      ["安装别名", item.Original && item.Original === item.Name ? "无" : item.Original && item.Name],
      ["分发来源", item.Distribution],
      ["安装基线", item.Baseline || "未核验"],
    ]));
    for (const evidence of sources(item).length ? sources(item) : [{}]) {
      const record = node("section", "", "record");
      const kind = evidence.Kind?.toLowerCase() === evidence.Manager?.toLowerCase() ? "" : evidence.Kind;
      record.append(node("h4", [evidence.Origin || unknown, evidence.Manager, kind].filter(Boolean).join(" · ")));
      const rows = [
        ["仓库", evidence.Repo], ["仓库内路径", evidence.Path],
        ["Ref / Commit", (evidence.Ref || unknown) + " / " + (evidence.Commit || unknown)],
        ["摘要", evidence.Hash ? (evidence.Algorithm || "算法未知") + " · " + evidence.Hash : unknown],
      ];
      if (evidence.Dir) rows.push(["声明目录", evidence.Dir]);
      if (evidence.From) rows.push(["From", evidence.From + "（仅作线索）"]);
      if (evidence.Agents) rows.push(["声明的 Agent", evidence.Agents]);
      record.append(fields(rows));
      facts.append(record);
    }
    facts.append(node("h3", "本机目录与实际入口 · " + entries(item).length));
    const locations = [["真实目录", item.Directory]];
    if (item.Project) locations.push(["项目 / 仓库", item.Project]);
    for (const e of entries(item)) {
      locations.push([e.Agent || unknown, [scopeLabel(e), e.Path || unknown].join(" · ")]);
    }
    facts.append(fields(locations));
    facts.append(node("small","使用记录仅反映本机调用，无法从当前文件推断历史版本。"));
  }

  const dialog = $("compare"), other = $("other-copy"), diff = $("differences");
  let comparisonID = 0;
  $("close-compare").onclick = () => dialog.close();
  function compare(left, copies) {
    $("left-name").textContent = left.Name + " · " + (left.Manager || unknown);
    $("left-path").textContent = left.Directory || unknown;
    other.replaceChildren(...copies.map(i => new Option([i.Name, i.Manager, scopeLabel(i), i.Directory].filter(Boolean).join(" · "), i.ID)));
    dialog.showModal();
    readDocument(left, $("left-doc"));
    other.onchange = async () => {
      const right = copies[other.selectedIndex];
      $("right-path").textContent = right.Directory || unknown;
      readDocument(right, $("right-doc"));
      diff.textContent = "正在对比文件…";
      const id = ++comparisonID;
      diff.scrollTop = 0;
      try {
        const result = await invoke("InventoryDiff", left.ID, right.ID);
        if (id !== comparisonID || !dialog.open) return;
        diff.replaceChildren();
        for (const issue of result.Issues || []) diff.append(node("p", issue.Message || issue.Code, "warning"));
        for (const [key,label] of [["Added","新增"], ["Missing","缺失"], ["Changed","变更"]]) {
          for (const path of result[key] || []) {
            const row = node("div", "", key);
            row.append(node("b", label), node("span", path));
            diff.append(row);
          }
        }
        if (!diff.childElementCount) diff.textContent = "未发现文件差异";
      } catch {
        if (id === comparisonID) diff.textContent = "对比失败，请刷新并检查目录权限。";
      }
    };
    other.onchange();
  }

  async function readDocument(item, pane) {
    pane.textContent = "读取中…";
    pane.scrollTop = 0;
    const id = pane.requestID = (pane.requestID || 0) + 1;
    try {
      const result = await invoke("InventoryPreview", item.ID);
      if (id !== pane.requestID) return;
      pane.textContent = result.Directory ? (result.Content || "文件为空") +
        (result.Truncated ? "\n… 仅显示前 256 KiB" : "") : "未找到可读取的 SKILL.md。";
    } catch {
      if (id === pane.requestID) pane.textContent = "读取失败，请检查文件权限。";
    }
  }
  return {open, invalidate, message, locate:reset, get busy() { return busy; }};
}
