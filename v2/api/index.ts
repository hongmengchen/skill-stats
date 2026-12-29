// Generated from OpenAPI by harness-core. Keep positional IPC callers type-safe.
import * as client from './client'
export const operations = {
  "Scan": (codex: Parameters<typeof client.callScan>[0]["codex"], claude: Parameters<typeof client.callScan>[0]["claude"], antigravity?: Parameters<typeof client.callScan>[0]["antigravity"]) => client.callScan({ codex, claude, antigravity }),
  "CancelScan": () => client.callCancelScan(),
  "GetStats": (filter: Parameters<typeof client.callGetStats>[0]["filter"]) => client.callGetStats({ filter }),
  "GetHistory": (filter: Parameters<typeof client.callGetHistory>[0]["filter"], skill: Parameters<typeof client.callGetHistory>[0]["skill"]) => client.callGetHistory({ filter, skill }),
  "LoadSettings": (codex?: Parameters<typeof client.callLoadSettings>[0]["codex"], claude?: Parameters<typeof client.callLoadSettings>[0]["claude"]) => client.callLoadSettings({ codex, claude }),
  "SaveSettings": (input: Parameters<typeof client.callSaveSettings>[0]["input"]) => client.callSaveSettings({ input }),
  "ResolveSession": (filter: Parameters<typeof client.callResolveSession>[0]["filter"], skill: Parameters<typeof client.callResolveSession>[0]["skill"], index: Parameters<typeof client.callResolveSession>[0]["index"]) => client.callResolveSession({ filter, skill, index }),
  "Preview": (filter: Parameters<typeof client.callPreview>[0]["filter"], skill: Parameters<typeof client.callPreview>[0]["skill"]) => client.callPreview({ filter, skill }),
  "CopyText": (text: Parameters<typeof client.callCopyText>[0]["text"]) => client.callCopyText({ text }),
  "Inventory": (path: Parameters<typeof client.callInventory>[0]["path"]) => client.callInventory({ path }),
  "SecurityAudit": (path: Parameters<typeof client.callSecurityAudit>[0]["path"]) => client.callSecurityAudit({ path }),
  "InventoryPreview": (id: Parameters<typeof client.callInventoryPreview>[0]["id"]) => client.callInventoryPreview({ id }),
  "InventoryDiff": (left: Parameters<typeof client.callInventoryDiff>[0]["left"], right: Parameters<typeof client.callInventoryDiff>[0]["right"]) => client.callInventoryDiff({ left, right }),
  "CancelInventory": () => client.callCancelInventory(),
  "OwnedBinding": () => client.callOwnedBinding(),
  "BindOwnedRepository": (path: Parameters<typeof client.callBindOwnedRepository>[0]["path"]) => client.callBindOwnedRepository({ path }),
  "RefreshOwnedRepository": () => client.callRefreshOwnedRepository()
} as const

export type Method = keyof typeof operations
export type Args<M extends Method> = Parameters<(typeof operations)[M]>
export type Result<M extends Method> = Awaited<ReturnType<(typeof operations)[M]>>
export function invoke<M extends Method>(method: M, ...args: Args<M>): Promise<Result<M>> {
  if (!Object.hasOwn(operations, method)) throw Error('Invalid plugin method')
  const call = operations[method] as (...args: Args<M>) => Promise<Result<M>>
  return call(...args)
}
