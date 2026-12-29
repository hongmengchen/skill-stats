import type { InventoryUI } from './dom.ts'
import type { InventoryItem, InventoryReport, Evidence } from '../api/client.ts'
import { renderRows } from './hd/virtual.ts'

type Section = { type: 'heading'; key: string; items: InventoryItem[] }
type Copy = { type: 'copy'; key: string; item: InventoryItem }
// Local paths only. A partially typed ranking filter must never expand the scan.
export function isRoot(value: string) {
  if (value.startsWith('\\')) return false
  const path = value.replaceAll('\\', '/')
  return (
    /^(?:[A-Za-z]:)?\/[^/]/.test(path) &&
    !/[<>:"|?*\u0000-\u001f]/.test(path.replace(/^[A-Za-z]:/, '')) &&
    !path.split('/').some((part) => part === '.' || part === '..')
  )
}

const unknown = '未知'
const summaryText = new Map([
  ['managers', '多个更新工具'],
  ['conflict', '来源冲突'],
  ['alias', '已改名'],
  ['multiple-sources', '同名多来源'],
  ['duplicate', '多个可见副本'],
  ['potential', '潜在冲突'],
  ['reference-missing', '引用缺失'],
  ['reference-cross', '跨来源引用'],
  ['reference-unknown', '引用未核验'],
  ['pending', '待拉取'],
  ['missing', '文件不完整'],
  ['permission', '权限不足'],
  ['unverified', '未核验'],
])
const scopes = new Map([
  ['global', '全局'],
  ['project', '项目'],
  ['library', '个人库'],
])
const linkLabels = new Map([
  ['direct', '真实目录'],
  ['symlink', '符号链接'],
  ['junction', '联接点'],
])
const hostSpecial = new Map([
  ['__local__', '本机目录'],
  ['__unknown__', '来源未知'],
])
const multiSourceCodes = new Set(['multiple-sources', 'conflict', 'duplicate'])
const aliasRefCodes = new Set(['alias', 'reference-missing', 'reference-cross', 'reference-unknown'])
const checkKinds = [
  ['multi-source', '同名多来源 / 旧副本'],
  ['alias-ref', '别名 / 引用异常'],
  ['shared', '多 Agent 共用'],
  ['split', '同名未共用'],
  ['unknown', '来源未知 / 未核验'],
]
const base = (path: string) => path?.split(/[\\/]/).filter(Boolean).at(-1) || ''
const unique = (list: string[]) => [...new Set(list.filter(Boolean))]
const sources = (item: InventoryItem) => item.Sources || []
const entries = (item: InventoryItem) => item.Entries || []
const names = (item: InventoryItem) =>
  [item.Name, item.Original, ...entries(item).map((e) => base(e.Path))].filter(Boolean).map((s) => s.toLowerCase())
const repos = (item: InventoryItem) => unique(sources(item).map((s) => s.Repo)).join(' / ')
const origins = (item: InventoryItem) => unique(sources(item).map((s) => s.Origin)).join('、')
const managers = (item: InventoryItem) =>
  unique([...(item.Manager || unknown).split('、'), ...sources(item).map((s) => s.Manager)])
const scopeLabel = (item: Pick<InventoryItem, 'Scope' | 'Project'>) =>
  item.Project && item.Scope === 'project' ? base(item.Project) : scopes.get(item.Scope) || unknown
const hostOfRepo = (repo: string) => {
  const value = String(repo || '').trim()
  const slash = value.indexOf('/')
  return slash > 0 ? value.slice(0, slash).toLowerCase() : ''
}
const hostLabel = (h: string) => hostSpecial.get(h) || h
const hosts = (item: InventoryItem) => {
  const found = unique(sources(item).map((s) => hostOfRepo(s.Repo)))
  if (found.length) return found
  if (sources(item).some((s) => s.Dir)) return ['__local__']
  return ['__unknown__']
}
const shortRepo = (repo: string) => {
  const value = String(repo || '').trim()
  const slash = value.indexOf('/')
  return slash > 0 ? value.slice(slash + 1) : value
}
const issueCodes = (item: InventoryItem) => (item.Issues || []).map((i) => i.Code).filter(Boolean)
const linkLabel = (link = '') => linkLabels.get(link) || ''

function recent(item: InventoryItem, stamp: (at: string) => string) {
  if (!item.Last || !Number.isFinite(Date.parse(item.Last))) return '暂无可识别记录'
  return stamp(item.Last).replace(/\s+/, ' ').slice(0, 16)
}

function issues(item: InventoryItem) {
  const warnings = (item.Issues || []).map((issue) => issue.Message || issue.Code)
  if (item.Ambiguous && !warnings.some((s) => s.includes('归属'))) {
    warnings.push('同名记录归属不确定，请核对会话中的实际路径。')
  }
  if (!item.Present && !warnings.length) warnings.push('未找到可读取的副本，请检查安装目录与入口。')
  return warnings
}

export function createInventory({
  $,
  invoke,
  copyToClipboard,
  node,
  stamp,
  number,
  preview,
  updateControls,
}: InventoryUI) {
  const lookup = $('lookup'),
    agent = $('agent-filter'),
    scope = $('scope-filter')
  const manager = $('manager-filter'),
    host = $('host-filter'),
    check = $('check-filter')
  const checkStrip = $('check-strip'),
    only = $('issues-only'),
    list = $('installations')
  const facts = $('facts'),
    empty = $('inv-empty'),
    status = $('inv-status')
  let report: InventoryReport | undefined,
    project: string | undefined,
    selectedID: string | undefined,
    exact = '',
    busy = false,
    request = 0
  let nameIndex = new Map<string, InventoryItem[]>()
  const items = () => report?.Items || []
  const otherCopies = (item: InventoryItem) => {
    const out = new Map<string, InventoryItem>()
    for (const n of names(item)) {
      for (const other of nameIndex.get(n) || []) {
        if (other.ID !== item.ID && other.Present) out.set(other.ID, other)
      }
    }
    return [...out.values()]
  }
  const matchesCheck = (item: InventoryItem, kind: string) => {
    if (!kind) return true
    const codes = issueCodes(item)
    if (kind === 'multi-source') return codes.some((c) => multiSourceCodes.has(c))
    if (kind === 'alias-ref') return codes.some((c) => aliasRefCodes.has(c))
    if (kind === 'shared') return entries(item).length >= 2
    if (kind === 'split') return item.Present && otherCopies(item).length > 0
    if (kind === 'unknown')
      return hosts(item).includes('__unknown__') || codes.includes('unknown') || codes.includes('unverified')
    return true
  }
  const root = () => {
    const value = $('project').value.trim()
    return isRoot(value) ? value : ''
  }

  function message(text: string) {
    $('scan-message').hidden = !text
    $('scan-message').textContent = text
  }

  function options(select: HTMLSelectElement, values: string[][]) {
    const value = select.value
    select.replaceChildren(select.options[0])
    for (const [id, label] of values) select.add(new Option(label, id))
    select.value = value
    if (select.selectedIndex < 0) select.selectedIndex = 0
  }

  function populate() {
    const all = items()
    nameIndex = new Map()
    for (const item of all) {
      if (!item.Present) continue
      for (const n of names(item)) {
        let bucket = nameIndex.get(n)
        if (!bucket) {
          bucket = []
          nameIndex.set(n, bucket)
        }
        if (!bucket.includes(item)) bucket.push(item)
      }
    }
    const agents = unique(all.flatMap((i) => entries(i).map((e) => e.Agent))).sort()
    const projects = unique(
      all.flatMap((i) => [i, ...entries(i)].filter((e) => e.Scope === 'project').map((e) => e.Project)),
    ).sort()
    options(
      agent,
      agents.map((a) => [a, a]),
    )
    options(
      manager,
      unique(all.flatMap(managers))
        .sort()
        .map((m) => [m, m]),
    )
    const hostCounts = new Map<string, number>()
    for (const item of all) {
      for (const h of hosts(item)) hostCounts.set(h, (hostCounts.get(h) || 0) + 1)
    }
    const rankHost = (h: string) => (h === '__unknown__' ? 3 : h === '__local__' ? 2 : h === 'github.com' ? 1 : 0)
    const sortedHosts = [...hostCounts.keys()].sort(
      (a, b) => rankHost(a) - rankHost(b) || hostCounts.get(b)! - hostCounts.get(a)! || a.localeCompare(b),
    )
    options(
      host,
      sortedHosts.map((h) => [h, `${hostLabel(h)} (${hostCounts.get(h)})`]),
    )
    options(scope, [...scopes, ...projects.map((p) => [p, p])])
    for (const key of ['Skills', 'Copies', 'Entrances', 'Historical'] as const) {
      $('inv-' + key.toLowerCase()).textContent = report ? number(report[key] || 0) : '—'
    }
    checkStrip.hidden = !report || !all.length
    checkStrip.replaceChildren()
    if (report && all.length) {
      for (const [kind, label] of checkKinds) {
        const count = all.filter((i) => matchesCheck(i, kind)).length
        if (!count) continue
        const pill = node('button', '', 'check-pill')
        pill.type = 'button'
        pill.dataset.kind = kind
        pill.setAttribute('aria-pressed', String(check.value === kind))
        pill.append(node('span', label), node('b', number(count)))
        pill.onclick = () => {
          check.value = check.value === kind ? '' : kind
          render()
        }
        checkStrip.append(pill)
      }
      if (!checkStrip.childElementCount) checkStrip.hidden = true
    }
    const diagnostics = $('diagnostics')
    const notes = report?.Diagnostics || []
    diagnostics.hidden = !notes.length
    diagnostics.open = notes.length > 0
    diagnostics.querySelector('summary')!.textContent = '扫描提示 · ' + notes.length
    diagnostics
      .querySelector('ul')!
      .replaceChildren(...notes.map((issue) => node('li', issue.Message || issue.Code)))
    render()
  }

  async function open(force = false) {
    const path = root()
    $('scan-root').textContent = $('scan-root').title = path
      ? '当前项目 · ' + path
      : $('project').value.trim()
        ? '项目路径无效，使用设置范围'
        : '按设置范围扫描'
    if (busy) return
    if (!force && report && project === path) {
      render()
      return
    }
    if (project !== path) invalidate()
    ++request
    project = path
    busy = true
    $('cancel-scan').disabled = false
    updateControls()
    $('inventory').setAttribute('aria-busy', 'true')
    $('inventory').querySelector<HTMLElement>('.panels')!.inert = true
    status.textContent = '扫描中…'
    if (!report) empty.textContent = '正在扫描本机技能…'
    message('正在扫描本机技能和 Agent 入口…')
    try {
      const result = await invoke('Inventory', path)
      if (path !== root()) return
      if (result.Cancelled) {
        status.textContent = '扫描已取消'
        message(
          (result.Diagnostics?.[0]?.Message || '扫描已取消。') +
            (report ? ' 仍显示上次结果。' : ' 点击刷新重试。'),
        )
      } else {
        report = result
        status.textContent = '扫描完成 · 更新于 ' + new Date().toTimeString().slice(0, 8)
        message('')
      }
    } catch {
      status.textContent = '扫描失败'
      message('无法读取技能库，请检查扫描设置和目录权限后刷新。' + (report ? ' 仍显示上次结果。' : ''))
    } finally {
      busy = false
      $('inventory').setAttribute('aria-busy', 'false')
      $('inventory').querySelector<HTMLElement>('.panels')!.inert = false
      updateControls()
      if (path !== root()) {
        invalidate()
        if (!$('inventory').hidden) open()
      } else populate()
    }
  }

  async function cancel() {
    const id = request
    $('cancel-scan').disabled = true
    message('正在取消扫描…')
    try {
      const cancelled = await invoke('CancelInventory')
      if (!cancelled && busy && id === request) message('扫描即将结束，正在等待结果…')
    } catch {
      if (busy && id === request) {
        message('取消失败，请重试或等待扫描结束。')
        $('cancel-scan').disabled = false
      }
    }
  }

  function invalidate() {
    report = undefined
    message('')
    status.textContent = ''
    populate()
  }

  function reset(name = '') {
    exact = name.toLowerCase()
    lookup.value = name
    agent.value = scope.value = manager.value = host.value = check.value = ''
    only.checked = false
    selectedID = ''
    list.scrollTop = 0
  }
  $('reset-filters').onclick = () => {
    reset()
    render()
    lookup.focus()
  }
  lookup.oninput = () => {
    exact = ''
    render()
  }
  agent.onchange =
    scope.onchange =
    manager.onchange =
    host.onchange =
    check.onchange =
    only.onchange =
      () => render()

  function matches(item: InventoryItem, query: string) {
    if (only.checked && !issues(item).length) return false
    if (manager.value && !managers(item).includes(manager.value)) return false
    if (host.value && !hosts(item).includes(host.value)) return false
    if (check.value && !matchesCheck(item, check.value)) return false
    const inScope = (e: Pick<InventoryItem, 'Scope' | 'Project'>) =>
      !scope.value || scope.value === e.Scope || (e.Scope === 'project' && scope.value === e.Project)
    if (
      agent.value
        ? !entries(item).some((e) => e.Agent === agent.value && inScope(e))
        : ![item, ...entries(item)].some(inScope)
    )
      return false
    if (exact) return names(item).some((n) => n === exact || n === exact.split(':').at(-1))
    return (
      !query ||
      [...names(item), repos(item), ...hosts(item).map(hostLabel), item.Distribution, item.SafeSource].some((s) =>
        s?.toLowerCase().includes(query),
      )
    )
  }

  function render() {
    for (const pill of checkStrip.querySelectorAll<HTMLElement>('.check-pill')) {
      pill.setAttribute('aria-pressed', String(check.value === pill.dataset.kind))
    }
    const query = lookup.value.trim().toLowerCase()
    $('reset-filters').hidden = !(
      query ||
      agent.value ||
      scope.value ||
      manager.value ||
      host.value ||
      check.value ||
      only.checked
    )
    const visible = items().filter((item) => matches(item, query))
    const active = visible.find((i) => i.ID === selectedID) || (exact && visible.length > 1 ? null : visible[0])
    $('matches').textContent = report ? (exact ? '同名匹配 · ' : '') + visible.length + ' 项' : ''
    list.replaceChildren()
    const groups = new Map<string, InventoryItem[]>()
    for (const item of visible) {
      const group = repos(item) || item.Distribution || '来源未知'
      if (!groups.has(group)) groups.set(group, [])
      groups.get(group)!.push(item)
    }
    const rows: (Section | Copy)[] = []
    for (const [key, group] of groups) {
      rows.push({ type: 'heading', key, items: group })
      for (const item of group) rows.push({ type: 'copy', key, item })
    }
    if (active) selectedID = active.ID
    renderRows(list, rows, {
      key: (row) => (row.type === 'copy' ? 'copy:' + row.item.ID : 'group:' + row.key),
      estimate: (row) => (row.type === 'heading' ? 34 : 62),
      active: rows.findIndex((row) => row.type === 'copy' && row.item === active),
      render: (row) => {
        const { key } = row
        if (row.type === 'heading') {
          const group = row.items
          const heading = node('h3', '', 'source-heading')
          const h = hostOfRepo(key)
          const displayName = h ? shortRepo(key) : key
          const label = node('span', displayName, 'label')
          label.title = key
          heading.append(label)
          if (h) {
            const badge = node('span', h, h === 'github.com' ? 'host-badge' : 'host-badge alt')
            badge.title = '来源主机：' + h
            heading.append(badge)
          } else if (group.every((i) => hosts(i).includes('__local__'))) {
            heading.append(node('span', '本机', 'host-badge'))
          }
          heading.append(node('small', group.length))
          return heading
        }
        const { item } = row
        const button = node('button', '', 'installation-row')
        button.title = [item.Name, item.Directory, ...issues(item)].filter(Boolean).join('\n')
        button.setAttribute('aria-pressed', String(item.ID === (selectedID || active?.ID)))
        button.append(node('strong', item.Name || unknown, 'label'))
        const warnings = issues(item)
        const split = item.Present ? otherCopies(item) : []
        const entryCount = entries(item).length
        if (warnings.length) {
          const summary = summaryText.get(item.Issues?.[0]?.Code) || warnings[0].split(/[，。；：]/)[0]
          button.append(
            node('span', summary + (warnings.length > 1 ? ' +' + (warnings.length - 1) : ''), 'warning label'),
          )
        } else button.append(node('small', scopeLabel(item), 'label'))
        const path = unique(sources(item).map((s) => s.Path)).join(' / ')
        const origin = path || base(key)
        const shareMeta = entryCount >= 2 ? `共用 ${entryCount} 入口` : split.length ? '同名未共用' : ''
        button.append(
          node(
            'small',
            [item.Manager || unknown, origin, shareMeta, warnings.length ? scopeLabel(item) : '']
              .filter(Boolean)
              .join(' · '),
            'label',
          ),
          node('small', recent(item, stamp), 'label'),
        )
        button.onclick = () => {
          list.querySelector('[aria-pressed="true"]')?.setAttribute('aria-pressed', 'false')
          button.setAttribute('aria-pressed', 'true')
          detail(item)
        }
        return button
      },
    })
    facts.hidden = !active
    empty.hidden = !!active
    if (active) {
      detail(active)
      list.querySelector('[aria-pressed="true"]')?.scrollIntoView({ block: 'nearest' })
    } else {
      list.scrollTop = 0
      facts.replaceChildren()
      empty.textContent = !report
        ? status.textContent || '等待扫描本机技能…'
        : visible.length
          ? '找到 ' + visible.length + ' 个同名候选，请从左侧选择要查看的副本。'
          : exact
            ? '未匹配到本机安装。历史记录可能来自其他目录或已移除的技能。'
            : items().length
              ? '没有符合条件的技能，请调整筛选。'
              : '扫描范围内未发现技能，请在设置中检查项目和个人技能仓库目录。'
      if (!visible.length && report) list.append(node('p', items().length ? '没有匹配项' : '未发现安装', 'hint'))
    }
  }

  function fields(rows: (string | number | undefined)[][]) {
    const dl = node('dl', '')
    for (const [label, value] of rows) dl.append(node('dt', label), node('dd', value || unknown))
    return dl
  }

  function action(label: string, click: () => void) {
    const button = node('button', label)
    button.onclick = click
    return button
  }

  function detail(item: InventoryItem) {
    selectedID = item.ID
    empty.hidden = true
    facts.hidden = false
    facts.scrollTop = 0
    const title = node('div', '', 'title-row')
    title.append(node('h2', item.Name || unknown))
    const copies = item.Present ? otherCopies(item) : []
    if (item.Present) {
      title.append(action('预览 SKILL.md', () => preview(item.Name, item.ID)))
      if (copies.length) title.append(action('对比副本', () => compare(item, copies)))
    }
    const last = recent(item, stamp)
    const usage = item.Count ? number(item.Count) + ' 次使用 · 最近 ' + last : last
    const subtitle = node(
      'small',
      [scopes.get(item.Scope) || unknown, base(item.Project), usage, '远端未检查'].filter(Boolean).join(' · '),
    )
    subtitle.title = '按本机记录匹配，无法从当前文件推断历史版本。'
    const evidenceTypes = origins(item)
    const summary = fields([
      ['去哪里改', item.Maintenance || '未知，请先核对维护仓库'],
      ['通过谁更新', item.Manager],
      [
        '判断依据',
        evidenceTypes ? evidenceTypes + (item.Maintenance ? '' : ' · 仅记录安装来源') : '未知，未找到来源记录',
      ],
    ])
    summary.className = 'guidance'
    facts.replaceChildren(title, subtitle, summary)
    const warnings = issues(item)
    if (warnings.length) {
      const block = node('section', '', 'advice')
      block.append(node('h3', '异常与建议 · ' + warnings.length))
      const codes = issueCodes(item)
      if (codes.includes('alias') && codes.some((c) => c.startsWith('reference-'))) {
        block.append(node('p', '当前安装存在别名且套件引用异常，请重点核对相对路径（如 ../成员名/SKILL.md）。'))
      }
      for (const warning of warnings) block.append(node('p', warning))
      facts.append(block)
    }

    const sourceTitle = node('div', '', 'title-row')
    sourceTitle.append(node('h3', '来源与版本'))
    if (item.SafeSource && item.SafeSource !== unknown) {
      const copy = action('复制脱敏来源', async () => {
        try {
          await copyToClipboard(item.SafeSource)
          copy.textContent = '已复制'
        } catch {
          copy.textContent = '复制失败'
          sourceTitle.after(node('p', '请手动复制以下脱敏来源\n' + item.SafeSource, 'manual-copy'))
          copy.disabled = true
        }
        if (!copy.disabled)
          setTimeout(() => {
            copy.textContent = '复制脱敏来源'
          }, 1800)
      })
      sourceTitle.append(copy)
    }
    facts.append(
      sourceTitle,
      fields([
        ['原名', item.Original],
        ['安装别名', item.Original && item.Original === item.Name ? '无' : item.Original && item.Name],
        ['分发来源', item.Distribution],
        ['安装基线', item.Baseline || '未核验'],
      ]),
    )
    for (const evidence of sources(item).length ? sources(item) : [{} as Partial<Evidence>]) {
      const record = node('section', '', 'record')
      const kind = evidence.Kind?.toLowerCase() === evidence.Manager?.toLowerCase() ? '' : evidence.Kind
      record.append(node('h4', [evidence.Origin || unknown, evidence.Manager, kind].filter(Boolean).join(' · ')))
      const rows = [
        ['仓库', evidence.Repo],
        ['仓库内路径', evidence.Path],
        ['Ref / Commit', (evidence.Ref || unknown) + ' / ' + (evidence.Commit || unknown)],
        ['摘要', evidence.Hash ? (evidence.Algorithm || '算法未知') + ' · ' + evidence.Hash : unknown],
      ]
      if (evidence.Dir) rows.push(['声明目录', evidence.Dir])
      if (evidence.From) rows.push(['From', evidence.From + '（仅作线索）'])
      if (evidence.Agents) rows.push(['声明的 Agent', evidence.Agents])
      record.append(fields(rows))
      facts.append(record)
    }
    facts.append(node('h3', '本机目录与实际入口 · ' + entries(item).length))
    const listEntries = entries(item)
    const shareAgents = unique(listEntries.map((e) => e.Agent))
    let shareText = '无 Agent 入口：当前仅存在于库目录或仓库中，未接入任何 Agent。'
    let shareClass = 'share-status'
    if (copies.length > 0) {
      shareText = `未完全共用：本机另存在 ${copies.length} 份同名独立副本（真实目录不同），可点击上方「对比副本」核查差异。`
      shareClass = 'share-status warn'
    } else if (listEntries.length >= 2) {
      shareText = `共用同一份文件：${shareAgents.join('、')} 的入口均指向下方同一真实目录。`
      shareClass = 'share-status ok'
    } else if (listEntries.length === 1) {
      const via = linkLabel(listEntries[0].Link)
      shareText = `单一入口：当前仅 ${listEntries[0].Agent || unknown} 接入此目录${via ? '（' + via + '）' : ''}。`
    }
    facts.append(node('p', shareText, shareClass))
    const locations = [['真实目录', item.Directory]]
    if (item.Project) locations.push(['项目 / 仓库', item.Project])
    for (const e of listEntries) {
      locations.push([
        e.Agent || unknown,
        [scopeLabel(e), linkLabel(e.Link), e.Path || unknown].filter(Boolean).join(' · '),
      ])
    }
    facts.append(fields(locations))
    facts.append(node('small', '使用记录仅反映本机调用，无法从当前文件推断历史版本。'))
  }

  const dialog = $('compare'),
    other = $('other-copy'),
    diff = $('differences')
  let comparisonID = 0
  $('close-compare').onclick = () => dialog.close()
  function compare(left: InventoryItem, copies: InventoryItem[]) {
    $('left-name').textContent = left.Name + ' · ' + (left.Manager || unknown)
    $('left-path').textContent = left.Directory || unknown
    other.replaceChildren(
      ...copies.map(
        (i) => new Option([i.Name, i.Manager, scopeLabel(i), i.Directory].filter(Boolean).join(' · '), i.ID),
      ),
    )
    dialog.showModal()
    readDocument(left, $('left-doc'))
    other.onchange = async () => {
      const right = copies[other.selectedIndex]
      $('right-path').textContent = right.Directory || unknown
      readDocument(right, $('right-doc'))
      diff.textContent = '正在对比文件…'
      const id = ++comparisonID
      diff.scrollTop = 0
      try {
        const result = await invoke('InventoryDiff', left.ID, right.ID)
        if (id !== comparisonID || !dialog.open) return
        diff.replaceChildren()
        for (const issue of result.Issues || []) diff.append(node('p', issue.Message || issue.Code, 'warning'))
        for (const [key, label] of [
          ['Added', '新增'],
          ['Missing', '缺失'],
          ['Changed', '变更'],
        ] as const) {
          for (const path of result[key] || []) {
            const row = node('div', '', key)
            row.append(node('b', label), node('span', path))
            diff.append(row)
          }
        }
        if (!diff.childElementCount) diff.textContent = '未发现文件差异'
      } catch {
        if (id === comparisonID) diff.textContent = '对比失败，请刷新并检查目录权限。'
      }
    }
    other.dispatchEvent(new Event('change'))
  }

  async function readDocument(item: InventoryItem, pane: HTMLElement & { requestID?: number }) {
    pane.textContent = '读取中…'
    pane.scrollTop = 0
    const id = (pane.requestID = (pane.requestID || 0) + 1)
    try {
      const result = await invoke('InventoryPreview', item.ID)
      if (id !== pane.requestID) return
      pane.textContent = result.Directory
        ? (result.Content || '文件为空') + (result.Truncated ? '\n… 仅显示前 256 KiB' : '')
        : '未找到可读取的 SKILL.md。'
    } catch {
      if (id === pane.requestID) pane.textContent = '读取失败，请检查文件权限。'
    }
  }
  return {
    open,
    cancel,
    invalidate,
    message,
    locate: reset,
    get busy() {
      return busy
    },
  }
}
