// 管理 API 客户端：admin 账号 + cookie 会话鉴权。
async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = {}
  if (body !== undefined) headers['Content-Type'] = 'application/json'
  const resp = await fetch(path, {
    method,
    headers,
    credentials: 'same-origin',
    body: body === undefined ? undefined : JSON.stringify(body)
  })
  if (resp.status === 401) {
    const err = new Error('未登录或会话已过期')
    err.name = 'Unauthorized'
    throw err
  }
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
  total_requests: number
  last_used_at?: string
}

export interface ModelEntry {
  name: string
  provider: string
  actual: string
  enable: boolean
}

export interface ProviderAccount {
  id: string
  provider: string
  name: string
  enable: boolean
  cred_digest: string
}

export interface AccountView {
  id: string
  provider: string
  name: string
  uid: string
  nickname: string
  realm: string
  status: 'online' | 'expiring' | 'expired' | 'disabled' | 'unknown'
  expires_at: string
  remain_secs: number
  ttl_secs: number
  is_permanent: boolean
  cred_digest: string
  cred_kind: string
  credits?: number | null
  credits_ok?: boolean
}

export interface AdminState {
  api_keys: APIKey[]
  models: ModelEntry[]
  accounts: ProviderAccount[]
}

export const api = {
  login: (username: string, password: string) =>
    request<{ username: string; token: string; expires_in: number }>('POST', '/api/admin/login', { username, password }),
  logout: () => request<{ status: string }>('POST', '/api/admin/logout'),
  me: () => request<{ username: string }>('GET', '/api/admin/me'),
  getState: () => request<AdminState>('GET', '/api/admin/state'),
  listAccounts: () => request<{ accounts: AccountView[] }>('GET', '/api/admin/accounts'),
  addKey: (name: string, key: string) =>
    request<{ id: string; status: string }>('POST', '/api/admin/keys', { name, key }),
  deleteKey: (key: string) =>
    request<{ status: string }>('DELETE', `/api/admin/keys/${encodeURIComponent(key)}`),
  setModel: (name: string, enable: boolean) =>
    request<{ name: string; enable: boolean }>('PUT', `/api/admin/models/${encodeURIComponent(name)}`, { enable }),
  addAccount: (provider: string, name: string, credential: string) =>
    request<{ id: string; status: string }>('POST', '/api/admin/accounts', { provider, name, credential }),
  deleteAccount: (id: string) =>
    request<{ status: string }>('DELETE', `/api/admin/accounts/${encodeURIComponent(id)}`),
  loginStart: (provider: string) =>
    request<{ state: string; auth_url: string; callback_url?: string; provider: string }>('POST', '/api/admin/accounts/login/start', { provider }),
  loginPoll: (state: string) =>
    request<LoginPollResult>('GET', `/api/admin/accounts/login/poll?state=${encodeURIComponent(state)}`),
  loginCallback: (state: string, callbackUrl: string) =>
    request<{ accepted: boolean; message: string }>('POST', '/api/admin/accounts/login/callback', { state, callback_url: callbackUrl }),
  refreshModels: () =>
    request<{ refreshed: { provider: string; models: string[] }[] }>('POST', '/api/admin/models/refresh'),
  accountCredits: (id: string) =>
    request<{ id: string; credits: number | null; ok: boolean; message: string }>('GET', `/api/admin/accounts/${encodeURIComponent(id)}/credits`),
  usageSummary: () =>
    request<UsageSummary>('GET', '/api/admin/usage/summary'),
  logs: (params: { page?: number; size?: number; status?: string; model?: string; days?: number }) => {
    const qs = new URLSearchParams()
    if (params.page) qs.set('page', String(params.page))
    if (params.size) qs.set('size', String(params.size))
    if (params.status) qs.set('status', params.status)
    if (params.model) qs.set('model', params.model)
    if (params.days) qs.set('days', String(params.days))
    return request<{ total: number; items: RequestLog[] }>('GET', `/api/admin/logs?${qs.toString()}`)
  }
}

export interface RequestLog {
  ts: number
  key_id: string
  key_name: string
  ip: string
  model: string
  mapped_model: string
  status: number
  prompt_tokens: number
  completion_tokens: number
  latency_ms: number
  first_token_ms: number
  stream: boolean
  error: string
}

export interface UsageSummary {
  today_requests: number
  today_tokens: number
  today_failed: number
  week_requests: number
  week_tokens: number
  week_failed: number
  total_requests: number
  total_tokens: number
  total_failed: number
  active_keys: number
  top_model: string
  trend: { day: string; requests: number; tokens: number; failed: number }[]
}

export interface LoginPollResult {
  status: 'waiting' | 'ready' | 'expired' | 'invalid' | 'save_failed' | 'failed'
  uid?: string
  nickname?: string
  access_token?: string
  expires_at?: number
  domain?: string
  realm?: string
  message?: string
  account_id?: string
}
