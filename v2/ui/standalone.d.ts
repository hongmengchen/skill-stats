interface Window {
  __TAURI_INTERNALS__?: unknown
  desk?: {
    invoke: (method: string, ...args: unknown[]) => Promise<unknown>
    on: {
      (event: 'visibility', handler: (visible: boolean) => void): () => void
      (event: 'project', handler: (value: { project?: string }) => void): () => void
    }
    route?: (method: 'session', params: { id: string; agent: string }) => Promise<unknown>
  }
}
