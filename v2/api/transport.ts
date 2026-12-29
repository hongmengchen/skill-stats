// Generated from OpenAPI by harness-core. Never send plugin requests over HTTP.
const order: Record<string, readonly string[]> = {
  "/skill-stats/Scan": ["codex","claude","antigravity"],
  "/skill-stats/CancelScan": [],
  "/skill-stats/GetStats": ["filter"],
  "/skill-stats/GetHistory": ["filter","skill"],
  "/skill-stats/LoadSettings": ["codex","claude"],
  "/skill-stats/SaveSettings": ["input"],
  "/skill-stats/ResolveSession": ["filter","skill","index"],
  "/skill-stats/Preview": ["filter","skill"],
  "/skill-stats/CopyText": ["text"],
  "/skill-stats/Inventory": ["path"],
  "/skill-stats/SecurityAudit": ["path"],
  "/skill-stats/InventoryPreview": ["id"],
  "/skill-stats/InventoryDiff": ["left","right"],
  "/skill-stats/CancelInventory": [],
  "/skill-stats/OwnedBinding": [],
  "/skill-stats/BindOwnedRepository": ["path"],
  "/skill-stats/RefreshOwnedRepository": []
}

export function invokeIPC<T>(url: string, options: RequestInit): Promise<T> {
  if (!Object.hasOwn(order, url) || options.method !== 'POST') throw Error('Invalid plugin operation')
  const params: Record<string, unknown> = typeof options.body === 'string' ? JSON.parse(options.body) : {}
  const names = order[url]
  let length = names.length
  while (length && !Object.hasOwn(params, names[length - 1])) length--
  const args = names.slice(0, length).map(name => params[name] ?? null)
  const { desk } = window as Window & { desk?: { invoke(method: string, ...args: unknown[]): Promise<unknown> } }
  if (!desk) throw Error('请从桌面端打开此工具')
  return desk.invoke(url.slice(url.lastIndexOf('/') + 1), ...args) as Promise<T>
}
