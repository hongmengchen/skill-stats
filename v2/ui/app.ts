import { sortRanks } from './ranking.ts'
import { createInventory, isRoot } from './inventory.ts'
import { createOwned } from './owned.ts'

import { invoke } from '../api'
import type { Preferences, Ranking, Filter, Usage } from '../api/client'
import { node, element as $, type Markdown } from './dom.ts'
import { clearRows, renderRows } from './hd/virtual.ts'
import { readOnce } from './hd/reads.ts'

type HistoryRow = Usage & { index: number; uses: number }
const tauri = !!window.__TAURI_INTERNALS__
const desktop = tauri || !window.desk
async function copyToClipboard(text: string) {
  if (new TextEncoder().encode(text).length > 1024 * 1024) throw Error('复制内容过大')
  if (tauri) return navigator.clipboard.writeText(text)
  return invoke('CopyText', text)
}

let prefs: Preferences
async function load() {
  const paths = tauri ? ['', ''] : ['cx', 'cc'].map((key) => localStorage.getItem(key) || '')
  prefs = await invoke('LoadSettings', paths[0], paths[1])
  if (desktop) document.documentElement.dataset.theme = prefs.Theme || 'system'
}
if (!desktop) {
  document.querySelector<HTMLElement>('.updates')!.hidden = true
  $('theme').parentElement!.hidden = true
} else if (tauri) {
  $('updateStatus').textContent = '由宿主检查更新并显示版本说明。'
}
const number = (n: number) => n.toLocaleString('zh-CN')
function day(date: Date) {
  return [date.getFullYear(), date.getMonth() + 1, date.getDate()].map((n) => String(n).padStart(2, '0')).join('-')
}
function stamp(value: string) {
  const date = new Date(value)
  return day(date) + '  ' + date.toTimeString().slice(0, 8)
}

const agentId: Record<string, string> = { Codex: 'codex', 'Claude Code': 'claude', Antigravity: 'antigravity' }
let grouped = true
let agent = '',
  selected = '',
  ranks: Ranking[] = [],
  filter: Filter = {}
let reports = '',
  generation = 0,
  historyID = 0
function notice(message: string) {
  $('notice').textContent = message
  $('notice').hidden = !message
}
function error(err: unknown) {
  notice('读取失败，请检查目录后刷新。' + String(err))
}

function getFilter(): Filter | null {
  const period = $('period').value
  const today = new Date()
  const first = new Date(today)
  if (period === 'custom') {
    if (!$('start').value || !$('end').value || $('start').value > $('end').value) return null
    return { Agent: agent, Start: $('start').value, End: $('end').value }
  }
  first.setDate(today.getDate() - Number(period) + 1)
  return { Agent: agent, Start: period === '0' ? '' : day(first), End: day(today) }
}

async function update() {
  const id = ++generation
  const query = getFilter()
  if (query) query.Project = $('project').value.trim()
  notice(query ? reports : '请选择有效的日期范围，开始日期应早于或等于结束日期。')
  try {
    const stats = query
      ? await readOnce(['skill-stats', 'stats', query], () => invoke('GetStats', query))
      : { Total: 0, Days: 0, Ranks: [] }
    if (id !== generation) return
    filter = query || {}
    ranks = stats.Ranks || []
    $('total').textContent = number(stats.Total)
    $('skills').textContent = number(ranks.length)
    $('days').textContent = number(stats.Days)
    renderRanking()
  } catch (err) {
    if (id === generation) error(err)
  }
}

function renderRanking() {
  const search = $('search').value.trim().toLowerCase()
  const list = $('ranking')
  clearRows(list)
  const visible = sortRanks(
    ranks.filter((r) => r.Skill.toLowerCase().includes(search)),
    $('sort').value,
  )
  const maximum = ranks.reduce((max, r) => Math.max(max, r.Count), 1)
  const active = visible.find((r) => r.Skill === selected) || visible[0]
  $('blank').hidden = !!active
  $('details').hidden = !active
  if (!active) {
    ++historyID
    $('blank').textContent = ranks.length ? '没有匹配的 Skill' : '当前范围内没有使用记录'
    list.append(node('p', ranks.length ? '请尝试其他关键词' : '请检查时间范围或数据目录', 'hint'))
    return
  }
  const initial = visible.indexOf(active)
  selected = active.Skill
  renderRows(list, visible, {
    key: (rank) => rank.Skill,
    estimate: () => 39,
    active: initial,
    render: (rank, i) => {
      const button = node('button', '', 'row')
      button.title = rank.Skill
      button.setAttribute('aria-pressed', String(rank.Skill === selected))
      const meter = node('span', '', 'meter')
      const bar = node('i', '')
      bar.style.width = (rank.Count / maximum) * 100 + '%'
      meter.append(bar)
      button.append(node('small', i + 1), node('span', rank.Skill, 'label'), meter, node('b', number(rank.Count)))
      button.onclick = () => showDetail(rank, button)
      return button
    },
  })
  const current = list.querySelector<HTMLElement>('[aria-pressed="true"]')

  showDetail(active, current)
}

async function showDetail(rank: Ranking, button?: HTMLElement | null) {
  const id = ++historyID
  $('ranking').querySelector('[aria-pressed="true"]')?.setAttribute('aria-pressed', 'false')
  button?.setAttribute('aria-pressed', 'true')
  selected = rank.Skill
  $('name').textContent = $('name').title = selected
  $('last').textContent = '最近使用  ' + stamp(rank.Last)
  $('count').textContent = number(rank.Count)
  $('codex').textContent = number(rank.Codex)
  $('claude').textContent = number(rank.Claude)
  $('gravity').textContent = number(rank.Antigravity)
  $('trend').replaceChildren()
  $('span').textContent = '读取中…'
  $('summary').textContent = $('point').textContent = ''
  const list = $('history')
  clearRows(list)
  list.scrollTop = 0
  $('by-session').disabled = $('by-time').disabled = true
  try {
    const scope = filter,
      skill = selected
    const data = (await invoke('GetHistory', scope, skill)) || []
    const rows: HistoryRow[] = data.map((row, index) => ({ ...row, index, uses: 1 }))
    if (id !== historyID) return
    drawTrend(rows)
    const groups = new Map<number, HistoryRow>()
    rows.forEach((row, index) => {
      row.index = index
      if (!groups.has(row.SessionGroup)) groups.set(row.SessionGroup, { ...row, uses: 0 })
      groups.get(row.SessionGroup)!.uses++
    })
    let entries: HistoryRow[]
    function display(bySession: boolean) {
      grouped = bySession
      $('by-session').setAttribute('aria-pressed', String(grouped))
      $('by-time').setAttribute('aria-pressed', String(!grouped))
      $('summary').textContent =
        (grouped ? number(rank.Sessions) + ' 个会话' : number(rows.length) + ' 次') + ' · 最新在前'
      entries = grouped ? [...groups.values()] : rows
      clearRows(list)
      list.scrollTop = 0
      renderHistory()
    }
    $('by-session').disabled = $('by-time').disabled = false
    $('by-session').onclick = () => display(true)
    $('by-time').onclick = () => display(false)
    function renderHistory() {
      renderRows(list, entries, {
        key: (row) => String(row.index),
        estimate: () => 60,
        render: (row) => {
          const entry = node('div', '', 'entry')
          const icon = node('img', '')
          icon.src = agentId[row.Agent] + '.png'
          icon.alt = row.Agent
          icon.title = row.Agent
          const canOpen = !!window.desk?.route
          const title = node(canOpen ? 'button' : 'span', row.Title || '未命名会话', 'label')
          title.title = title.textContent || ''
          if (canOpen) {
            title.title += ' · 查看会话'
            title.onclick = () =>
              invoke('ResolveSession', scope, skill, row.index)
                .then((id) => window.desk?.route?.('session', { id, agent: agentId[row.Agent] }))
                .catch((err) => notice('无法打开会话。请确认已安装并启用最新的 Harness Sessions。' + String(err)))
          }
          const info = node(
            'small',
            [row.Project || '无项目', grouped ? number(row.uses) + ' 次使用' : row.Source].join(' · '),
            'label',
          )
          info.title = info.textContent || ''
          const time = node(
            'time',
            stamp(row.At).slice(new Date(row.At).getFullYear() === new Date().getFullYear() ? 5 : 0, 17),
          )
          time.title = stamp(row.At)
          entry.append(icon, title, time, info)
          return entry
        },
      })
    }
    display(grouped)
  } catch (err) {
    if (id === historyID) {
      $('span').textContent = '读取失败'
      error(err)
    }
  }
}

let scanning = false,
  readingLogs: false | symbol = false
const inventory = createInventory({ $, invoke, copyToClipboard, node, stamp, number, preview, updateControls })
const owned = createOwned({ $, invoke, copyToClipboard, node, stamp, renderMarkdown, updateControls })
function updateControls() {
  $('refresh').disabled = $('settings').disabled = scanning || inventory.busy || owned.busy
  $('cancel-scan').hidden = !inventory.busy && !readingLogs
}
$('cancel-scan').onclick = async () => {
  if (inventory.busy) return inventory.cancel()
  if (!readingLogs) return
  const request = readingLogs
  $('cancel-scan').disabled = true
  $('status').textContent = '正在取消扫描…'
  try {
    const cancelled = await invoke('CancelScan')
    if (!cancelled && request === readingLogs) $('status').textContent = '正在等待扫描结果…'
  } catch {
    if (request !== readingLogs) return
    $('status').textContent = '取消失败，请重试或等待扫描结束。'
    $('cancel-scan').disabled = false
  }
}
function showPage(page: string, name?: string) {
  for (const id of ['usage', 'inventory', 'owned']) {
    $(id).hidden = id !== page
    $(id + '-tab').setAttribute('aria-pressed', String(id === page))
  }
  updateControls()
  if (page === 'inventory') {
    if (name) inventory.locate(name)
    if (scanning) $('inv-status').textContent = '正在读取本地记录，随后扫描技能…'
    else inventory.open()
  }
  if (page === 'owned') owned.open()
}
$('usage-tab').onclick = () => showPage('usage')
$('inventory-tab').onclick = () => showPage('inventory')
$('owned-tab').onclick = () => showPage('owned')
$('locate').onclick = () => showPage('inventory', selected)

async function scan() {
  scanning = true
  updateControls()
  inventory.invalidate()
  $('status').textContent = '正在扫描本地会话…'
  try {
    await load()
    if (tauri) {
      readingLogs = Symbol()
      $('cancel-scan').disabled = false
      updateControls()
    }
    const report = await invoke('Scan', prefs.Codex, prefs.Claude, prefs.Antigravity || '')
    readingLogs = false
    updateControls()
    if (report.Cancelled) {
      $('status').textContent = '扫描已取消'
      notice('已保留上次完成的统计，点击刷新可重新扫描。')
      if (!ranks.length) $('blank').textContent = '点击刷新重新扫描'
      return
    }
    const messages = (report.Missing || []).map((name) => name + ' 未找到日志目录')
    if (report.Failed) messages.push(report.Failed + ' 个文件或目录读取失败（可能包含损坏的压缩日志），刷新可重试')
    if (report.Skipped) messages.push('跳过 ' + report.Skipped + ' 条异常记录')
    reports = messages.join(' · ')
    $('status').textContent =
      '已扫描 ' + number(report.Sessions) + ' 个会话 · 更新于 ' + new Date().toTimeString().slice(0, 8)
    await update()
  } catch {
    $('status').textContent = '扫描失败'
    $('blank').textContent = '请检查数据目录'
    notice('本地记录或设置读取失败，请检查配置格式和目录权限后刷新。')
  } finally {
    readingLogs = false
    scanning = false
    updateControls()
    if (!$('inventory').hidden) inventory.open()
  }
}

$('agents').onclick = (e) => {
  const chosen = e.target instanceof Element ? e.target.closest('button') : null
  if (!chosen) return
  agent = chosen.dataset.agent ?? ''
  for (const button of $('agents').children) button.setAttribute('aria-pressed', String(button === chosen))
  update()
}
$('period').onchange = () => {
  $('dates').hidden = $('period').value !== 'custom'
  if (!$('dates').hidden && !$('start').value) {
    $('start').value = filter?.Start || day(new Date())
    $('end').value = filter?.End || day(new Date())
  }
  update()
}
$('start').onchange = $('end').onchange = update
$('search').oninput = renderRanking
$('sort').onchange = () => {
  renderRanking()
  $('ranking').scrollTop = 0
}
$('refresh').onclick = () =>
  !$('owned').hidden ? owned.refresh() : !$('inventory').hidden ? inventory.open(true) : scan()
const fields = {
  cx: 'Codex',
  cc: 'Claude',
  ag: 'Antigravity',
  projects: 'Projects',
  repositories: 'Repositories',
  magpie: 'Magpie',
  theme: 'Theme',
} as const
$('check').onclick = async () => {
  const button = $('check')
  const status = $('updateStatus')
  button.disabled = true
  try {
    if (
      Object.entries(fields).some(
        ([id, key]) => $(id as keyof typeof fields).value.trim() !== (prefs[key] || (id === 'theme' ? 'system' : '')),
      )
    ) {
      status.textContent = '数据目录有未保存的修改，请先保存或取消修改再更新。'
      return
    }
    if (!window.desk) throw Error('宿主服务未就绪，请刷新。')
    status.textContent = '正在请求宿主检查更新…'
    const result = await window.desk.invoke('$update')
    status.textContent =
      (typeof result === 'string'
        ? result
        : result && typeof result === 'object' && 'message' in result
          ? String(result.message)
          : '') || '已交由宿主处理更新。'
  } catch (err) {
    status.textContent = err instanceof Error ? err.message : String(err)
  } finally {
    button.disabled = false
  }
}
$('settings').onclick = async () => {
  try {
    await load()
  } catch {
    const notify = !$('owned').hidden ? owned.message : !$('inventory').hidden ? inventory.message : notice
    notify('设置损坏或无法读取，请检查配置文件格式和访问权限后重试。')
    return
  }
  for (const [id, key] of Object.entries(fields))
    $(id as keyof typeof fields).value = prefs[key] || (id === 'theme' ? 'system' : '')
  $('settings-error').hidden = true
  $('config').showModal()
}
$('cancel').onclick = () => $('config').close()
$('config').addEventListener('keydown', (event) => {
  if (event.key === 'Enter' && !event.isComposing && event.target instanceof HTMLInputElement) {
    event.preventDefault()
    $('save-settings').click()
  }
})
$('save-settings').onclick = async (e) => {
  e.preventDefault()
  const values = { ...prefs }
  for (const [id, key] of Object.entries(fields)) {
    values[key] = $(id as keyof typeof fields).value.trim()
    if (!['projects', 'repositories', 'magpie'].includes(id)) continue
    const roots = values[key]
      .split('\n')
      .map((s) => s.trim())
      .filter(Boolean)
    if (!roots.every(isRoot)) {
      $('settings-error').textContent = '请填写本机目录的完整绝对路径，避免使用相对路径或磁盘根目录。'
      $('settings-error').hidden = false
      $(id).focus()
      return
    }
    values[key] = roots.join('\n')
  }
  try {
    await invoke('SaveSettings', values)
  } catch {
    $('settings-error').textContent = '设置保存失败，请检查目录和写入权限。'
    $('settings-error').hidden = false
    return
  }
  $('config').close()
  scan()
}
scan()

const panels = document.querySelector<HTMLElement>('.panels')!
const grip = node('div', '')
grip.tabIndex = 0
grip.setAttribute('aria-orientation', 'vertical')
grip.setAttribute('aria-valuemin', '34')
grip.setAttribute('aria-valuemax', '58')
grip.setAttribute('role', 'separator')
grip.setAttribute('aria-label', '调整排行宽度')
grip.style.cssText =
  'position:absolute;top:0;bottom:0;width:10px;cursor:col-resize;left:calc(var(--split,42%) - 5px)'
panels.append(grip)
function resize(n: number) {
  const percent = Math.max(34, Math.min(58, n))
  grip.setAttribute('aria-valuenow', String(Math.round(percent)))
  panels.style.setProperty('--split', percent + '%')
  if (!tauri) localStorage.setItem('skillSplit', String(percent))
}
resize(tauri ? 42 : Number(localStorage.getItem('skillSplit')) || 42)
grip.onpointerdown = (e) => grip.setPointerCapture(e.pointerId)
grip.onpointermove = (e) => {
  if (grip.hasPointerCapture(e.pointerId))
    resize((100 * (e.clientX - panels.getBoundingClientRect().left)) / panels.clientWidth)
}
grip.onkeydown = (e) => {
  if (['ArrowLeft', 'ArrowRight'].includes(e.key))
    resize(Number(grip.getAttribute('aria-valuenow')) + (e.key === 'ArrowLeft' ? -2 : 2))
}

$('project').oninput = update
window.desk?.on?.('project', (ctx) => {
  $('project').value = ctx.project || ''
  update()
  if (!scanning && !$('inventory').hidden) inventory.open()
})

// Use calendar dates so daylight-saving changes never shift a bar.
function drawTrend(rows: Usage[]) {
  if (!rows.length) {
    $('span').textContent = '暂无记录'
    return
  }
  const utc = (d: string) => Date.parse(d + 'T00:00:00Z') / 86400000
  const label = (d: number) => new Date(d * 86400000).toISOString().slice(0, 10)
  const start = utc(filter.Start || day(new Date(rows.at(-1)!.At)))
  const end = utc(filter.End || day(new Date()))
  const span = end - start + 1
  const step = Math.max(1, Math.ceil(span / 32))
  const bins = Array.from({ length: Math.ceil(span / step) }, () => [0, 0, 0])
  const dates = new Set()
  for (const row of rows) {
    const date = day(new Date(row.At))
    dates.add(date)
    const bin = bins[Math.floor((utc(date) - start) / step)]
    if (bin) bin[['Codex', 'Claude Code', 'Antigravity'].indexOf(row.Agent)]++
  }
  const sum = (b: number[]) => b[0] + b[1] + b[2]
  const peak = Math.max(...bins.map(sum), 1)
  const summary = dates.size + ' 天活跃 · 峰值 ' + peak + ' 次'
  $('point').textContent = summary
  const from = label(start).slice(0, 4) === label(end).slice(0, 4) ? 5 : 0
  $('span').textContent =
    label(start).slice(from) + ' – ' + label(end).slice(from) + (step > 1 ? ' · 每 ' + step + ' 天' : ' · 每天')
  const plot = $('trend')
  for (const [i, bin] of bins.entries()) {
    const first = start + i * step,
      last = Math.min(end, first + step - 1)
    const value = label(first) + (last > first ? ' 至 ' + label(last) : '') + ' · ' + sum(bin) + ' 次'
    const bar = node('div', '', 'bin')
    bar.setAttribute('role', 'img')
    bar.title = value + '\nCodex ' + bin[0] + ' · Claude Code ' + bin[1] + ' · Antigravity ' + bin[2]
    bar.setAttribute('aria-label', bar.title)
    bar.tabIndex = i === bins.length - 1 ? 0 : -1
    bar.onkeydown = (e) => {
      if (!['ArrowLeft', 'ArrowRight'].includes(e.key)) return
      const next = e.key === 'ArrowLeft' ? bar.previousElementSibling : bar.nextElementSibling
      if (next instanceof HTMLElement) {
        bar.tabIndex = -1
        next.tabIndex = 0
        next.focus()
      }
    }
    bar.onfocus = bar.onmouseenter = () => {
      $('point').textContent = value
    }
    bar.onblur = bar.onmouseleave = () => {
      $('point').textContent = summary
    }
    for (const [j, amount] of bin.entries()) {
      if (!amount) continue
      const slice = node('i', '', ['codex', 'claude', 'gravity'][j])
      slice.style.height = (amount / peak) * 100 + '%'
      bar.append(slice)
    }
    plot.append(bar)
  }
}

let previewID = 0,
  previewSource = '',
  previewTruncated = false,
  copyTimer: ReturnType<typeof setTimeout> | undefined
const copyIcon =
  '<svg aria-hidden="true" viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="8" y="8" width="11" height="12" rx="2"/><path d="M16 8V6a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v9a2 2 0 0 0 2 2h2"/></svg>'
function readerMode(mode: string, focus = false) {
  const preview = mode === 'preview'
  for (const [id, active] of [
    ['reader-preview', preview],
    ['reader-source', !preview],
  ] as const) {
    $(id).setAttribute('aria-selected', String(active))
    $(id).tabIndex = active ? 0 : -1
    if (active && focus) $(id).focus()
  }
  $('rendered').hidden = !preview
  $('markdown').hidden = preview
}
$('reader-modes').onclick = (e) => {
  const tab = e.target instanceof Element ? e.target.closest('[role="tab"]') : null
  if (tab) readerMode(tab.id === 'reader-preview' ? 'preview' : 'source')
}
$('reader-modes').onkeydown = (e) => {
  if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(e.key)) return
  const current = $('reader-preview').getAttribute('aria-selected') === 'true'
  e.preventDefault()
  readerMode(e.key === 'Home' ? 'preview' : e.key === 'End' ? 'source' : current ? 'source' : 'preview', true)
}
async function copyText(text: string, partial = false) {
  const id = previewID
  try {
    await copyToClipboard(text)
    if (id !== previewID) return
    $('reader-message').textContent = partial ? '已复制已加载的部分' : '已复制'
  } catch {
    if (id !== previewID) return
    $('reader-message').textContent = '复制失败，请手动选择文本'
  }
  clearTimeout(copyTimer)
  copyTimer = setTimeout(() => {
    $('reader-message').textContent = ''
  }, 3000)
}
$('copy-markdown').onclick = () => copyText(previewSource, previewTruncated)
// Keep the preview inert: only validated, embedded skill-local images are used.
function renderMarkdown(p: Markdown, panel = $('rendered'), copy: (text: string) => void = copyText) {
  panel.replaceChildren()
  if (p.Metadata) {
    const details = document.createElement('details'),
      summary = node('summary', '文件元数据'),
      metadata = node('pre', p.Metadata)
    details.className = 'md-metadata'
    details.append(summary, metadata)
    panel.append(details)
  }
  const template = document.createElement('template')
  template.innerHTML = p.Rendered || ''
  const allowed = new Set([
    'P',
    'BR',
    'HR',
    'H1',
    'H2',
    'H3',
    'H4',
    'H5',
    'H6',
    'BLOCKQUOTE',
    'UL',
    'OL',
    'LI',
    'PRE',
    'CODE',
    'EM',
    'STRONG',
    'DEL',
    'TABLE',
    'THEAD',
    'TBODY',
    'TR',
    'TH',
    'TD',
    'INPUT',
    'A',
    'IMG',
  ])
  for (const el of [...template.content.querySelectorAll('*')]) {
    if (!allowed.has(el.tagName)) {
      el.remove()
      continue
    }
    if (el.tagName === 'IMG') {
      const alt = el.getAttribute('alt') || '',
        src = el.getAttribute('src') || ''
      let key = ''
      try {
        key = decodeURIComponent(src)
      } catch {}
      const image = p.Images?.[key]
      if (typeof image === 'string' && /^data:image\/(?:png|jpeg|gif|webp);base64,[a-z0-9+/=]+$/i.test(image)) {
        const safe = document.createElement('img')
        safe.alt = alt
        safe.src = image
        safe.loading = 'lazy'
        el.replaceWith(safe)
      } else {
        const placeholder = node('span', alt ? '〔图片：' + alt + '〕' : '〔图片〕', 'md-image')
        placeholder.title = '仅显示技能目录内的安全图片'
        el.replaceWith(placeholder)
      }
      continue
    }
    if (el.tagName === 'A') {
      const label = node('span', '', 'md-link')
      label.title = '链接（仅预览）：' + (el.getAttribute('href') || '')
      label.append(...el.childNodes)
      el.replaceWith(label)
      continue
    }
    const checked = el.tagName === 'INPUT' && el.hasAttribute('checked')
    const start = el.tagName === 'OL' ? el.getAttribute('start') : null
    for (const attr of [...el.attributes]) el.removeAttribute(attr.name)
    if (el instanceof HTMLInputElement) {
      el.type = 'checkbox'
      el.disabled = true
      el.checked = checked
    } else if (el.tagName === 'OL' && /^\d{1,9}$/.test(start || '')) el.setAttribute('start', start!)
  }
  for (const pre of template.content.querySelectorAll('pre')) {
    const code = pre.querySelector('code')
    if (!code) continue
    const button = node('button', '', 'md-code-copy')
    button.type = 'button'
    button.title = '复制代码'
    button.setAttribute('aria-label', '复制代码')
    button.innerHTML = copyIcon
    button.onclick = () => copy(code.textContent)
    pre.append(button)
  }
  panel.append(template.content)
  if (!panel.childNodes.length)
    panel.append(node('p', p.Content ? '暂无可渲染的内容。' : '文件为空。', 'md-empty'))
}
$('close-preview').onclick = () => $('reader').close()
$('reader').onclose = () => {
  previewID++
  clearTimeout(copyTimer)
}
$('preview').onclick = () => preview(selected)
async function preview(name: string, installationID?: string) {
  const id = ++previewID
  $('skill-heading').textContent = name + ' / SKILL.md'
  previewSource = ''
  previewTruncated = false
  $('location').textContent = '正在定位本机技能目录…'
  $('rendered').replaceChildren()
  $('markdown').textContent = ''
  $('reader-message').textContent = ''
  $('reader-limit').hidden = true
  $('copy-markdown').disabled = true
  readerMode('preview')
  $('reader').showModal()
  try {
    const p = installationID
      ? await invoke('InventoryPreview', installationID)
      : await invoke('Preview', filter, name)
    if (id !== previewID) return
    $('location').textContent = p.Directory
      ? (p.ByName ? '按名称匹配 · 请核对目录\n' : '') + p.Directory
      : '未找到可读取的本机 SKILL.md。技能可能已移除，或只记录了命令名称。'
    previewSource = p.Content || ''
    previewTruncated = !!p.Truncated
    $('markdown').textContent = previewSource
    $('copy-markdown').disabled = !previewSource
    $('reader-limit').hidden = !previewTruncated
    if (p.Directory) renderMarkdown(p)
    $('rendered').scrollTop = 0
    $('markdown').scrollTop = 0
  } catch {
    if (id === previewID) $('location').textContent = '读取失败，请检查本机文件权限。'
  }
}
