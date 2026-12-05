// 管理 API 客户端：X-Admin-Key 鉴权。
const ADMIN_KEY_STORAGE = 'all2api.admin_key'

export function getAdminKey(): string {
  return localStorage.getItem(ADMIN_KEY_STORAGE) ?? ''
}

export function setAdminKey(key: string) {
  localStorage.setItem(ADMIN_KEY_STORAGE, key)
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = { 'X-Admin-Key': getAdminKey() }
  if (body !== undefined) headers['Content-Type'] = 'application/json'
  const resp = await fetch(path, {
    method,
    headers,
    body: body === undefined ? undefined : JSON.stringify(body)
  })
  if (!resp.ok) {
    let msg = `HTTP ${resp.status}`
    try {
      const j = await resp.json()
      if (j.error) msg = j.error
    } catch { /* 保留状态码消息 */ }
    throw new Error(msg)
  }
  return resp.json() as Promise<T>
}

export interface APIKey {
  id: string
  key: string
  name: string
  enable: boolean
}

export interface ModelEntry {
  name: string
  provider: string
  actual: string
  enable: boolean
}

export interface AdminState {
  api_keys: APIKey[]
  models: ModelEntry[]
}

export const api = {
  getState: () => request<AdminState>('GET', '/api/admin/state'),
  addKey: (name: string, key: string) =>
    request<{ id: string; status: string }>('POST', '/api/admin/keys', { name, key }),
  deleteKey: (key: string) =>
    request<{ status: string }>('DELETE', `/api/admin/keys/${encodeURIComponent(key)}`),
  setModel: (name: string, enable: boolean) =>
    request<{ name: string; enable: boolean }>('PUT', `/api/admin/models/${encodeURIComponent(name)}`, { enable })
}
