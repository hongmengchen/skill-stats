import type { invoke } from '../api'
import type { OwnedSkill, PreviewData } from '../api/client'

type ElementFor<T extends string> = T extends
  | 'usage-tab'
  | 'inventory-tab'
  | 'owned-tab'
  | 'cancel-scan'
  | 'refresh'
  | 'settings'
  | 'locate'
  | 'preview'
  | 'by-session'
  | 'by-time'
  | 'reset-filters'
  | 'owned-submit'
  | 'close-compare'
  | 'close-preview'
  | 'reader-preview'
  | 'reader-source'
  | 'copy-markdown'
  | 'cancel'
  | 'save-settings'
  | 'check'
  | 'releaseLink'
  ? HTMLElementTagNameMap['button']
  : T extends
        | 'period'
        | 'sort'
        | 'agent-filter'
        | 'scope-filter'
        | 'manager-filter'
        | 'host-filter'
        | 'check-filter'
        | 'other-copy'
        | 'theme'
    ? HTMLElementTagNameMap['select']
    : T extends
          | 'start'
          | 'end'
          | 'project'
          | 'search'
          | 'lookup'
          | 'issues-only'
          | 'owned-repository'
          | 'owned-search'
          | 'cx'
          | 'cc'
          | 'ag'
          | 'magpie'
      ? HTMLElementTagNameMap['input']
      : T extends 'compare' | 'reader' | 'config'
        ? HTMLElementTagNameMap['dialog']
        : T extends 'projects' | 'repositories'
          ? HTMLElementTagNameMap['textarea']
          : T extends 'diagnostics'
            ? HTMLDetailsElement
            : HTMLElement

export function element<T extends string>(id: T): ElementFor<T> {
  const el = document.getElementById(id)
  if (!el) throw Error('缺失界面元素 ' + id)
  return el as ElementFor<T>
}

export function node<K extends keyof HTMLElementTagNameMap>(tag: K, text: string | number = '', cls = '') {
  const el = document.createElement(tag)
  if (el instanceof HTMLButtonElement) el.type = 'button'
  el.textContent = String(text)
  if (cls) el.className = cls
  return el
}
type Common = {
  $: typeof element
  invoke: typeof invoke
  copyToClipboard: (text: string) => Promise<unknown>
  node: typeof node
  stamp: (at: string) => string
  updateControls: () => void
}
export type InventoryUI = Common & {
  number: (n: number) => string
  preview: (skill: string, id?: string) => void
}
export type Markdown = Pick<PreviewData, 'Content' | 'Rendered'> & Partial<PreviewData>
export type OwnedUI = Common & {
  renderMarkdown: (preview: Markdown, panel: HTMLElement, copy: (text: string) => void) => void
}
