import type { OwnedUI } from './dom.ts'
import type { OwnedSnapshot, OwnedSkill } from '../api/client.ts'
import { renderRows } from './hd/virtual.ts'
export function createOwned({ $, invoke, copyToClipboard, node, stamp, renderMarkdown, updateControls }: OwnedUI) {
  const input = $('owned-repository'),
    list = $('owned-list'),
    search = $('owned-search')
  let snapshot: OwnedSnapshot | undefined,
    selected = '',
    binding = '',
    initialized = false,
    busy = false

  function message(text: string) {
    $('owned-message').textContent = text
    $('owned-message').hidden = !text
  }
  function setBusy(value: boolean) {
    busy = value
    input.disabled = $('owned-submit').disabled = value
    $('owned').setAttribute('aria-busy', String(value))
    updateControls()
  }
  function reason(error: unknown) {
    const value = String(error instanceof Error ? error.message : error || '')
    const known =
      /(?:请输入公开 GitHub 仓库，格式为 owner\/repo 或 https:\/\/github\.com\/owner\/repo。|无法读取仓库绑定位置。|无法读取仓库绑定，请检查配置文件权限。|仓库绑定配置损坏，请重新绑定。|仓库读取成功，但无法保存绑定；请检查配置目录权限。|请先绑定公开 GitHub 仓库。|无法连接 GitHub，请检查网络后重试。|仓库不存在或无法公开访问，请检查地址。|GitHub 暂时拒绝访问，请稍后重试并确认仓库公开。|GitHub 返回 HTTP \d+，请稍后重试。|仓库快照过大，无法读取。|仓库快照下载不完整，请重试。|仓库快照损坏或包含不安全路径，未更新内容。|仓库文件过多，无法完整读取。|技能路径过深，无法完整读取仓库。|技能文件过大或过多，无法完整读取仓库。|技能文件由 Git LFS 管理，暂不支持读取。)/
    return value.match(known)?.[0] || '读取失败，请检查网络与配置后重试。'
  }
  function copy(text: string) {
    const status = $('owned-status'),
      old = status.textContent
    copyToClipboard(text).then(
      () => {
        status.textContent = '已复制代码'
      },
      () => {
        status.textContent = '复制失败，请手动选择文本'
      },
    )
    setTimeout(() => {
      if (status.textContent === '已复制代码' || status.textContent === '复制失败，请手动选择文本')
        status.textContent = old
    }, 3000)
  }
  function detail(item?: OwnedSkill) {
    $('owned-empty').hidden = !!item
    $('owned-detail').hidden = !item
    if (!item) return
    $('owned-name').textContent = item.Name
    $('owned-path').textContent = item.Path
    $('owned-warning').hidden = !item.MetadataWarning
    $('owned-warning').textContent = item.MetadataWarning ? '技能元数据格式无法解析，名称使用目录名。' : ''
    renderMarkdown(item, $('owned-rendered'), copy)
    $('owned-detail').scrollTop = 0
  }
  function render() {
    const all = snapshot?.Skills || []
    const term = search.value.trim().toLocaleLowerCase()
    const visible = all.filter((item) =>
      [item.Name, item.Description, item.Path].some((value) => (value || '').toLocaleLowerCase().includes(term)),
    )
    $('owned-count').textContent = snapshot ? (term ? visible.length + ' / ' : '') + all.length + ' 个' : ''
    renderRows(list, visible, {
      key: (item) => item.Path,
      estimate: () => 76,
      active: visible.findIndex((item) => item.Path === selected),
      render: (item) => {
        const button = node('button', '', 'owned-row')
        button.type = 'button'
        button.setAttribute('aria-pressed', String(item.Path === selected))
        const name = node('strong', item.Name),
          description = node('span', item.Description || '暂无说明')
        const path = node('small', item.Path)
        name.title = item.Name
        description.title = item.Description || '暂无说明'
        path.title = item.Path
        button.append(name, description, path)
        button.onclick = () => {
          selected = item.Path
          for (const row of list.querySelectorAll('.owned-row'))
            row.setAttribute('aria-pressed', String(row === button))
          detail(item)
        }
        return button
      },
    })
    if (snapshot && !visible.length)
      list.append(node('p', term ? '没有匹配的技能' : '仓库中未发现 SKILL.md', 'owned-list-empty'))
  }
  function accept(next: OwnedSnapshot) {
    const previousRepo = snapshot?.Repository
    snapshot = next
    binding = next.Repository
    input.value = binding
    const items = next.Skills || []
    if (previousRepo !== binding || !items.some((item) => item.Path === selected)) selected = items[0]?.Path || ''
    const revision = next.Revision ? ' · ' + next.Revision.slice(0, 12) : ''
    $('owned-source-info').textContent = binding + ' · GitHub 默认分支' + revision
    $('owned-status').textContent = '更新于 ' + stamp(next.FetchedAt)
    $('owned-empty').textContent = '仓库中未发现 SKILL.md。'
    message(next.SkippedLinks ? '已跳过 ' + next.SkippedLinks + ' 个仓库链接，链接指向的技能未读取。' : '')
    render()
    detail(items.find((item) => item.Path === selected))
  }
  async function open() {
    if (initialized || busy) return
    initialized = true
    setBusy(true)
    try {
      binding = await invoke('OwnedBinding')
      if (!binding) return
      input.value = binding
      message('正在读取仓库默认分支…')
      accept(await invoke('RefreshOwnedRepository'))
    } catch (err) {
      message(reason(err))
    } finally {
      setBusy(false)
    }
  }
  async function refresh() {
    if (busy) return
    if (!binding) {
      message('请先绑定公开 GitHub 仓库。')
      return
    }
    setBusy(true)
    message('正在刷新仓库默认分支…')
    try {
      accept(await invoke('RefreshOwnedRepository'))
    } catch (err) {
      message(reason(err) + (snapshot ? ' 当前仍显示上次读取的快照。' : ''))
    } finally {
      setBusy(false)
    }
  }
  input.onkeydown = (event) => {
    if (event.key === 'Enter' && !event.isComposing) {
      event.preventDefault()
      $('owned-submit').click()
    }
  }
  $('owned-submit').onclick = async (event) => {
    event.preventDefault()
    if (busy) return
    const value = input.value.trim()
    if (!value) {
      message('请输入公开 GitHub 仓库。')
      return
    }
    setBusy(true)
    message('正在读取并绑定仓库…')
    try {
      accept(await invoke('BindOwnedRepository', value))
    } catch (err) {
      message(reason(err) + (snapshot ? ' 当前仍显示原仓库快照。' : ''))
    } finally {
      setBusy(false)
    }
  }
  search.oninput = render
  return {
    open,
    refresh,
    message,
    get busy() {
      return busy
    },
  }
}
