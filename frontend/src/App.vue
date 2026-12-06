<script setup lang="ts">
import { onMounted, onUnmounted, ref, computed, watch } from 'vue'
import { api, type AdminState, type APIKey, type ModelEntry, type ProviderAccount, type AccountView, type UsageSummary, type RequestLog } from './api'
import { afterLogin, currentRoute, navigate, requireAuthRoute, type Route } from './router'

const loggedIn = ref(false)
const state = ref<AdminState | null>(null)
const error = ref('')
const busy = ref(false)
// 登录表单
const username = ref('admin')
const password = ref('')
const page = ref<Route>('keys')
// 密钥添加弹窗
const addKeyDialog = ref(false)
const newKeyName = ref('')
const showKey = ref<Record<string, boolean>>({})
// 账号表单
const accProvider = ref('workbuddy')
// 跳转登录流程
const loginPhase = ref<'idle' | 'waiting' | 'success' | 'error'>('idle')
const loginMessage = ref('')
const loginAuthURL = ref('')
const loginState = ref('')
const loginCallbackURL = ref('')
const callbackURLInput = ref('')
let pollTimer: number | null = null
// 积分缓存：账号 ID → { credits, ok }
const creditsMap = ref<Record<string, { credits: number | null; ok: boolean; message: string }>>({})
const creditsBusy = ref(false)

async function loadCredits() {
  if (creditsBusy.value) return
  creditsBusy.value = true
  try {
    await Promise.all(accountViews.value
      .filter(a => a.provider === 'workbuddy' || a.provider === 'codearts')
      .map(async a => {
        try {
          const res = await api.accountCredits(a.id)
          creditsMap.value[a.id] = { credits: res.credits, ok: res.ok, message: res.message }
        } catch (e) {
          creditsMap.value[a.id] = { credits: null, ok: false, message: e instanceof Error ? e.message : String(e) }
        }
      }))
  } finally {
    creditsBusy.value = false
  }
}
// 账号仪表盘
const accountViews = ref<AccountView[]>([])
const accSearch = ref('')
const statusFilter = ref<'all' | 'online' | 'expiring' | 'expired' | 'disabled'>('all')
const addDialogOpen = ref(false)
let accountsRefreshTimer: number | null = null

watch(page, currentPage => {
  if (accountsRefreshTimer !== null) {
    window.clearInterval(accountsRefreshTimer)
    accountsRefreshTimer = null
  }
  if (currentPage === 'accounts') {
    accountsRefreshTimer = window.setInterval(() => {
      loadAccounts()
    }, 30_000)
  }
})

async function loadAccounts() {
  try {
    accountViews.value = (await api.listAccounts()).accounts
    loadCredits() // 异步拉积分余额（WorkBuddy 账号）
  } catch { /* 账号列表失败不阻塞整页 */ }
}

const statusCounts = computed(() => {
  const c: Record<string, number> = { all: accountViews.value.length, online: 0, expiring: 0, expired: 0, disabled: 0 }
  for (const a of accountViews.value) c[a.status] = (c[a.status] ?? 0) + 1
  return c
})

const filteredAccounts = computed(() => {
  let list = accountViews.value
  if (statusFilter.value !== 'all') list = list.filter(a => a.status === statusFilter.value)
  const q = accSearch.value.trim().toLowerCase()
  if (q) {
    list = list.filter(a =>
      (a.nickname || '').toLowerCase().includes(q) ||
      (a.name || '').toLowerCase().includes(q) ||
      (a.uid || '').toLowerCase().includes(q) ||
      a.id.toLowerCase().includes(q))
  }
  return list
})

function statusLabel(s: string) {
  return { online: '在线', expiring: '需处理', expired: '已过期', disabled: '已停用', unknown: '未知' }[s] ?? s
}

function fmtRemain(secs: number) {
  if (secs <= 0) return '已过期'
  const d = Math.floor(secs / 86400)
  const h = Math.floor((secs % 86400) / 3600)
  const m = Math.floor((secs % 3600) / 60)
  if (d > 0) return `${d}.${Math.floor(h / 6)} 天`
  if (h > 0) return `${h}.${Math.floor(m / 6)} 时`
  return `${m} 分钟`
}

function expiryPercent(a: AccountView) {
  if (a.is_permanent || a.ttl_secs <= 0) return 100
  return Math.max(2, Math.min(100, Math.round(a.remain_secs * 100 / a.ttl_secs)))
}

function expiryColor(a: AccountView) {
  if (a.is_permanent) return '#059669'
  const pct = a.ttl_secs > 0 ? a.remain_secs / a.ttl_secs : 0
  if (pct > 0.5) return '#059669'
  if (pct > 0.15) return '#d97706'
  return '#dc2626'
}

function statusDot(a: AccountView) {
  if (a.status === 'online') return '#059669'
  if (a.status === 'expiring') return '#d97706'
  if (a.status === 'expired') return '#dc2626'
  return '#9ca3af'
}

function avatarNum(a: AccountView, idx: number) { return idx + 1 }

// routeTo：侧边栏导航 + 浏览器前进后退都走这里。
function routeTo(r: Route) {
  page.value = r
  navigate(r)
}

function onHashChange() {
  const r = requireAuthRoute(loggedIn.value)
  if (r !== null) page.value = r
}

async function load() {
  error.value = ''
  try {
    state.value = await api.getState()
    loggedIn.value = true
    // 会话有效且当前在登录页：跳回目标页（相当于已登录访问 /login 重定向）
    if (currentRoute() === 'login') {
      page.value = afterLogin()
    } else if (currentRoute() !== page.value) {
      page.value = currentRoute()
    }
  } catch (e) {
    if (e instanceof Error && e.name === 'Unauthorized') {
      loggedIn.value = false
      requireAuthRoute(false)
    } else {
      error.value = e instanceof Error ? e.message : String(e)
    }
  }
}

async function login() {
  error.value = ''
  busy.value = true
  try {
    await api.login(username.value.trim(), password.value)
    password.value = ''
    await load()
    // 登录成功：跳回目标页或默认账号页（参考 workbuddy-manager 的 replace 行为）
    page.value = afterLogin()
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e)
  } finally {
    busy.value = false
  }
}

async function logout() {
  try { await api.logout() } catch { /* 忽略注销失败 */ }
  loggedIn.value = false
  state.value = null
  // 登出跳转登录页（URL 可见变化，等同 router.replace('/login')）
  routeTo('login')
  page.value = 'login'
}

async function addKey() {
  error.value = ''
  busy.value = true
  try {
    // 密钥值自动生成（sk- + 随机 hex），用户只填名称。
    const key = 'sk-' + Math.random().toString(16).slice(2) + Math.random().toString(16).slice(2)
    await api.addKey(newKeyName.value.trim(), key)
    newKeyName.value = ''
    addKeyDialog.value = false
    await load()
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e)
  } finally {
    busy.value = false
  }
}

async function deleteKey(key: string) {
  error.value = ''
  try {
    await api.deleteKey(key)
    await load()
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e)
  }
}

async function toggleModel(m: ModelEntry) {
  error.value = ''
  try {
    await api.setModel(m.name, !m.enable)
    await load()
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e)
  }
}

async function addAccount() {
  error.value = ''
  busy.value = true
  try {
    // 跳转登录：请求 authUrl，新窗口打开，开始轮询
    const res = await api.loginStart(accProvider.value)
    loginState.value = res.state
    loginAuthURL.value = res.auth_url
    loginCallbackURL.value = res.callback_url || ''
    callbackURLInput.value = ''
    loginPhase.value = 'waiting'
    loginMessage.value = '已打开授权页面，请在完成后回到此处等待结果'
    window.open(res.auth_url, '_blank')
    startPolling()
  } catch (e) {
    loginPhase.value = 'error'
    loginMessage.value = e instanceof Error ? e.message : String(e)
  } finally {
    busy.value = false
  }
}

function startPolling() {
  stopPolling()
  pollTimer = window.setInterval(async () => {
    if (document.hidden) return // 页面在后台时暂停轮询（对齐参考项目）
    try {
      const res = await api.loginPoll(loginState.value)
      if (res.status === 'ready') {
        stopPolling()
        loginPhase.value = 'success'
        loginMessage.value = `账号「${res.nickname || res.uid}」添加成功`
        await load()
        await loadAccounts()
        window.setTimeout(() => { loginPhase.value = 'idle'; addDialogOpen.value = false }, 1800)
      } else if (res.status === 'expired') {
        stopPolling()
        loginPhase.value = 'error'
        loginMessage.value = '授权已过期，请重新发起登录'
      } else if (res.status === 'invalid') {
        stopPolling()
        loginPhase.value = 'error'
        loginMessage.value = '登录会话丢失（服务可能已重启），请重新发起'
      } else if (res.status === 'save_failed') {
        stopPolling()
        loginPhase.value = 'error'
        loginMessage.value = '授权成功但保存失败：' + (res.nickname || '')
      } else if (res.status === 'failed') {
        stopPolling()
        loginPhase.value = 'error'
        loginMessage.value = res.message || 'CodeArts 登录失败'
      }
    } catch { /* 单次失败忽略，连续失败由过期机制兜底 */ }
  }, 2000)
}

function stopPolling() {
  if (pollTimer !== null) {
    window.clearInterval(pollTimer)
    pollTimer = null
  }
}

function cancelLogin() {
  stopPolling()
  loginPhase.value = 'idle'
  loginState.value = ''
  loginAuthURL.value = ''
  loginCallbackURL.value = ''
  callbackURLInput.value = ''
}

async function submitCodeArtsCallback() {
  try {
    const result = await api.loginCallback(loginState.value, callbackURLInput.value.trim())
    loginMessage.value = result.message
    callbackURLInput.value = ''
  } catch (e) {
    loginMessage.value = e instanceof Error ? e.message : String(e)
  }
}

async function deleteAccount(id: string) {
  error.value = ''
  try {
    await api.deleteAccount(id)
    await load()
    await loadAccounts()
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e)
  }
}

const keys = computed<APIKey[]>(() => state.value?.api_keys ?? [])
const models = computed<ModelEntry[]>(() => state.value?.models ?? [])
const accounts = computed<ProviderAccount[]>(() => state.value?.accounts ?? [])
const keyCount = computed(() => keys.value.filter(k => k.enable).length)
const modelCount = computed(() => models.value.filter(m => m.enable).length)
const accountCount = computed(() => accounts.value.length)

// 模型按 Provider 分组（分卡片展示）；echo 是内置验证平台，不在面板展示。
const modelGroups = computed(() => {
  const groups: { provider: string; items: ModelEntry[] }[] = []
  for (const m of models.value) {
    if (m.provider === 'echo') continue
    let g = groups.find(x => x.provider === m.provider)
    if (!g) {
      g = { provider: m.provider, items: [] }
      groups.push(g)
    }
    g.items.push(m)
  }
  return groups
})

const refreshBusy = ref(false)

async function refreshModels() {
  error.value = ''
  refreshBusy.value = true
  try {
    await api.refreshModels()
    await load()
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e)
  } finally {
    refreshBusy.value = false
  }
}

function fmtTime(rfc3339: string) {
  try {
    return new Date(rfc3339).toLocaleString('zh-CN', { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' })
  } catch {
    return rfc3339
  }
}

function fmtCredits(v: number | null | undefined) {
  if (v === null || v === undefined) return '—'
  return Number.isInteger(v) ? String(v) : v.toFixed(2)
}

// 接入信息：Base URL 以浏览器地址推断（同源部署）。
const apiBase = `${window.location.origin}/v1`
// 第一个启用的密钥（接入信息栏展示用）。
const firstKey = computed<APIKey | null>(() => keys.value.find(k => k.enable) ?? null)

function copyText(label: string, text: string) {
  navigator.clipboard.writeText(text).then(() => {
    error.value = ''
    copyTip.value = `${label} 已复制`
    window.setTimeout(() => { copyTip.value = '' }, 1500)
  }).catch(() => {
    error.value = '复制失败，请手动选择文本复制'
  })
}
const copyTip = ref('')
// 用量与日志
const usage = ref<UsageSummary | null>(null)
const logItems = ref<RequestLog[]>([])
const logTotal = ref(0)
const logPage = ref(1)
const logStatus = ref<'all' | 'ok' | 'error'>('all')
const logModel = ref('')

async function loadUsage() {
  try { usage.value = await api.usageSummary() } catch { /* 忽略 */ }
}

async function loadLogs() {
  try {
    const res = await api.logs({ page: logPage.value, size: 20, status: logStatus.value === 'all' ? undefined : logStatus.value, model: logModel.value || undefined, days: 7 })
    logItems.value = res.items
    logTotal.value = res.total
  } catch { /* 忽略 */ }
}

function fmtTokens(n: number) {
  if (n >= 1e9) return (n / 1e9).toFixed(1) + 'B'
  if (n >= 1e6) return (n / 1e6).toFixed(1) + 'M'
  if (n >= 1e3) return (n / 1e3).toFixed(1) + 'K'
  return String(n)
}

function maskKey(key: string) {
  if (key.length <= 10) return key
  return key.slice(0, 6) + '••••••' + key.slice(-4)
}

onMounted(() => {
  // 初始路由：未登录 → #/login（requireAuthRoute 内部处理）
  page.value = requireAuthRoute(loggedIn.value) ?? 'login'
  window.addEventListener('hashchange', onHashChange)
  load()
  loadAccounts()
})

onUnmounted(() => {
  window.removeEventListener('hashchange', onHashChange)
  if (accountsRefreshTimer !== null) {
    window.clearInterval(accountsRefreshTimer)
    accountsRefreshTimer = null
  }
})
</script>

<template>
  <!-- 登录页：居中圆角卡，用户名+密码 -->
  <div v-if="!loggedIn" class="login-page">
    <div class="login-wrap">
      <div class="login-head">
        <div class="login-icon">◆</div>
        <h1>all2api</h1>
        <p>统一积分模型 · OpenAI 兼容网关</p>
      </div>
      <form class="login-card" @submit.prevent="login">
        <label for="username">用户名</label>
        <input id="username" v-model="username" name="username" autocomplete="username" placeholder="admin" />
        <label for="password">密码</label>
        <input id="password" v-model="password" name="password" type="password"
               autocomplete="current-password" placeholder="管理员密码" />
        <button type="submit" :disabled="busy">{{ busy ? '登录中…' : '进入面板' }}</button>
        <p v-if="error" class="err">{{ error }}</p>
        <p class="hint">未配置 admin_password 时，密码在服务启动日志中查看</p>
      </form>
    </div>
  </div>

  <!-- 主布局：侧边栏 + 内容 -->
  <div v-else class="shell">
    <aside class="sidebar">
      <div class="brand">
        <div class="brand-icon">◆</div>
        <div>
          <div class="brand-name">all2api</div>
          <div class="brand-sub">管理面板</div>
        </div>
      </div>
      <nav>
        <button :class="{ active: page === 'usage' }" @click="routeTo('usage')">用量</button>
        <button :class="{ active: page === 'keys' }" @click="routeTo('keys')">API Key</button>
        <button :class="{ active: page === 'accounts' }" @click="routeTo('accounts')">账号</button>
        <button :class="{ active: page === 'models' }" @click="routeTo('models')">模型</button>
        <button :class="{ active: page === 'logs' }" @click="routeTo('logs')">日志</button>
      </nav>
      <div class="sidebar-foot">
        <button class="link" @click="logout">退出登录</button>
      </div>
    </aside>

    <main class="main">
      <header class="topbar">
        <h2>{{ page === 'keys' ? 'API Key' : page === 'models' ? '模型' : page === 'usage' ? '用量仪表盘' : page === 'logs' ? '请求日志' : '上游账号' }}</h2>
        <span class="badge-group">
          <span class="badge">{{ accountCount }} 个账号</span>
          <span class="badge">{{ keyCount }} 个密钥</span>
          <span class="badge">{{ modelCount }} 个模型启用</span>
        </span>
      </header>

      <p v-if="error" class="err banner">{{ error }}</p>

      <!-- 用量仪表盘（参考 workbuddy-manager dashboard：统计卡 + 趋势 + top 模型） -->
      <section v-if="page === 'usage'">
        <div class="page-head">
          <div>
            <h2 class="page-title">仪表盘</h2>
            <p class="page-sub">网关调用量、Token 用量与失败总览</p>
          </div>
          <button class="tool" @click="loadUsage">↻ 刷新</button>
        </div>
        <div v-if="usage" class="stat-grid">
          <div class="stat-card"><div class="stat-label">今日请求</div><div class="stat-num">{{ usage.today_requests }}</div><div class="stat-sub">{{ usage.today_failed }} 次失败</div></div>
          <div class="stat-card"><div class="stat-label">今日 Token</div><div class="stat-num">{{ fmtTokens(usage.today_tokens) }}</div><div class="stat-sub">&nbsp;</div></div>
          <div class="stat-card"><div class="stat-label">近 7 天请求</div><div class="stat-num">{{ usage.week_requests }}</div><div class="stat-sub">{{ fmtTokens(usage.week_tokens) }} tokens</div></div>
          <div class="stat-card"><div class="stat-label">累计请求</div><div class="stat-num">{{ usage.total_requests }}</div><div class="stat-sub">{{ fmtTokens(usage.total_tokens) }} tokens</div></div>
          <div class="stat-card"><div class="stat-label">活跃密钥</div><div class="stat-num">{{ usage.active_keys }}</div><div class="stat-sub">Top: {{ usage.top_model || '—' }}</div></div>
        </div>
        <div v-if="usage" class="card trend-card">
          <h3>近 14 天调用趋势</h3>
          <div class="trend">
            <div v-for="d in usage.trend" :key="d.day" class="trend-col" :title="d.day + '：' + d.requests + ' 次 / ' + fmtTokens(d.tokens) + ' tokens'">
              <div class="trend-bar" :style="{ height: Math.max(2, Math.min(100, d.tokens / Math.max(1, Math.max(...usage.trend.map(x => x.tokens))) * 100)) + 'px' }"></div>
              <div class="trend-day">{{ d.day.slice(5) }}</div>
            </div>
          </div>
        </div>
        <div v-if="!usage" class="card"><p class="empty">加载中…</p></div>
      </section>

      <!-- 调用日志（参考 workbuddy-manager logs：筛选 + 表格 + 分页） -->
      <section v-if="page === 'logs'">
        <div class="page-head">
          <div>
            <h2 class="page-title">请求日志</h2>
            <p class="page-sub">网关每一次调用记录（含状态、延迟与 Token 计量）</p>
          </div>
          <button class="tool" @click="loadLogs">↻ 刷新</button>
        </div>
        <div class="filter-bar">
          <input v-model="logModel" class="search" placeholder="按模型名过滤" @keyup.enter="logPage = 1; loadLogs()" />
          <div class="filter-group">
            <button v-for="(label, key) in { all: '全部', ok: '成功', error: '失败' }" :key="key"
                    class="chip" :class="{ active: logStatus === key }"
                    @click="logStatus = key as any; logPage = 1; loadLogs()">{{ label }}</button>
          </div>
        </div>
        <div class="card table-card">
          <table>
            <thead><tr><th>时间</th><th>密钥</th><th>IP</th><th>模型</th><th>状态</th><th>Token</th><th>总耗时</th><th class="ta-r">操作</th></tr></thead>
            <tbody>
              <tr v-for="l in logItems" :key="l.ts + l.model">
                <td class="small">{{ fmtTime(new Date(l.ts * 1000).toISOString()) }}</td>
                <td>{{ l.key_name || '—' }}</td>
                <td><code class="muted small">{{ l.ip || '—' }}</code></td>
                <td><code>{{ l.model }}</code></td>
                <td><span class="pill" :class="l.status >= 200 && l.status < 300 ? 'on' : 'off'">{{ l.status }}</span></td>
                <td><span class="usage-num">{{ fmtTokens(l.prompt_tokens + l.completion_tokens) }}</span></td>
                <td class="small">{{ (l.latency_ms / 1000).toFixed(2) }}s</td>
                <td class="ta-r"><span class="muted small" :title="l.error">{{ l.error ? '✗ ' + l.error.slice(0, 24) : '—' }}</span></td>
              </tr>
              <tr v-if="logItems.length === 0"><td colspan="8" class="empty">暂无日志（发起一次推理调用后出现）</td></tr>
            </tbody>
          </table>
        </div>
        <div v-if="logTotal > 20" class="pager">
          <button class="mini" :disabled="logPage <= 1" @click="logPage--; loadLogs()">上一页</button>
          <span class="small muted">第 {{ logPage }} 页 / 共 {{ Math.ceil(logTotal / 20) }} 页（{{ logTotal }} 条）</span>
          <button class="mini" :disabled="logPage >= Math.ceil(logTotal / 20)" @click="logPage++; loadLogs()">下一页</button>
        </div>
      </section>

      <section v-if="page === 'accounts'">
        <div class="page-head">
          <div>
            <h2 class="page-title">账号管理</h2>
            <p class="page-sub">上游账号池：凭据有效性、状态与连通性</p>
          </div>
          <div class="toolbar">
            <button class="tool" @click="load(); loadAccounts()">↻ 刷新</button>
            <button class="tool primary" @click="addDialogOpen = !addDialogOpen">＋ 添加账号</button>
          </div>
        </div>

        <!-- 搜索与状态筛选 -->
        <div class="filter-bar">
          <input v-model="accSearch" class="search" placeholder="搜索昵称 / UID / 账号 ID" />
          <div class="filter-group">
            <span class="filter-label">状态</span>
            <button v-for="(label, key) in { all: '全部', online: '可用', expiring: '需处理', expired: '已过期', disabled: '已停用' }"
                    :key="key" class="chip" :class="{ active: statusFilter === key }" @click="statusFilter = key as any">
              {{ label }} <span class="chip-n">{{ statusCounts[key] ?? 0 }}</span>
            </button>
          </div>
        </div>

        <!-- 账号表 -->
        <div class="card table-card">
          <table>
            <thead>
              <tr><th>账号</th><th>UID</th><th>状态</th><th>积分余额</th><th>Token 有效期</th><th class="ta-r">操作</th></tr>
            </thead>
            <tbody>
              <tr v-for="(a, idx) in filteredAccounts" :key="a.id">
                <td>
                  <div class="acc-cell">
                    <div class="avatar">{{ avatarNum(a, idx) }}</div>
                    <div class="acc-name">
                      <div class="acc-title">{{ a.nickname || a.name || '未命名' }}</div>
                      <div class="acc-sub">
                        <span class="pill src">{{ a.provider }}</span>
                        <span v-if="a.realm" class="realm">{{ a.realm === 'global' ? '国际版' : '国内版' }}</span>
                      </div>
                    </div>
                  </div>
                </td>
                <td><code class="muted mono">{{ a.uid || a.id }}</code></td>
                <td>
                  <span class="status">
                    <span class="dot" :style="{ background: statusDot(a) }"></span>
                    {{ statusLabel(a.status) }}
                  </span>
                </td>
                <td>
                  <span v-if="(a.provider === 'workbuddy' || a.provider === 'codearts') && creditsMap[a.id]" class="credits" :title="creditsMap[a.id].message">
                    <span class="credits-num" :class="{ low: creditsMap[a.id].ok && (creditsMap[a.id].credits ?? 0) < 200 }">{{ creditsMap[a.id].ok ? fmtCredits(creditsMap[a.id].credits) : '—' }}</span>
                    <span class="pill mini-pill" :class="creditsMap[a.id].ok ? 'on' : 'off'">{{ creditsMap[a.id].ok ? '实时' : '未获取' }}</span>
                  </span>
                  <span v-else class="muted small">—</span>
                </td>
                <td>
                  <div v-if="a.is_permanent" class="perm">永久有效</div>
                  <div v-else-if="a.remain_secs > 0 || a.status === 'expired'" class="expiry">
                    <div class="expiry-text" :style="{ color: expiryColor(a) }">{{ fmtRemain(a.remain_secs) }}</div>
                    <div class="bar"><div class="bar-fill" :style="{ width: expiryPercent(a) + '%', background: expiryColor(a) }"></div></div>
                  </div>
                  <div v-else class="muted">—</div>
                </td>
                <td class="ta-r">
                  <button class="danger" @click="deleteAccount(a.id)">删除</button>
                </td>
              </tr>
              <tr v-if="filteredAccounts.length === 0">
                <td colspan="6" class="empty">
                  {{ accountViews.length === 0 ? '暂无账号，点击右上角「添加账号」添加第一个' : '没有匹配筛选条件的账号' }}
                </td>
              </tr>
            </tbody>
          </table>
        </div>

        <!-- 添加账号：跳转登录流程 -->
        <div v-if="addDialogOpen" class="card add-card">
          <div class="card-head">
            <h3>添加账号</h3>
            <p>选择平台后跳转到官方授权页登录（支持手机号验证码），完成后自动回到此处</p>
          </div>
          <div class="add-col">
            <template v-if="loginPhase === 'idle'">
              <div class="row2">
                <select v-model="accProvider">
                  <option value="workbuddy">WorkBuddy（跳转登录）</option>
                  <option value="codearts">CodeArts（浏览器授权）</option>
                </select>
              </div>
              <div class="add-actions">
                <button class="primary" :disabled="busy" @click="addAccount">前往授权登录</button>
                <button @click="cancelLogin">取消</button>
              </div>
            </template>
            <template v-else-if="loginPhase === 'waiting'">
              <div class="login-flow">
                <div class="spinner"></div>
                <p>{{ loginMessage }}</p>
                <p class="hint">授权页面在新窗口打开；完成后此处会自动确认（最多等 5 分钟）</p>
                <template v-if="accProvider === 'codearts'">
                  <p class="hint">Docker 或远程部署时，授权页可能无法访问网关回环地址。请复制授权完成后浏览器地址栏中的回调 URL 粘贴到这里。</p>
                  <code v-if="loginCallbackURL" class="callback-url">{{ loginCallbackURL }}</code>
                  <textarea v-model="callbackURLInput" rows="2" placeholder="粘贴授权完成后的回调 URL"></textarea>
                  <button :disabled="!callbackURLInput.trim()" @click="submitCodeArtsCallback">提交授权回调</button>
                </template>
                <a v-if="loginAuthURL" :href="loginAuthURL" target="_blank" class="auth-link">重新打开授权页面 ↗</a>
                <button @click="cancelLogin">取消</button>
              </div>
            </template>
            <template v-else-if="loginPhase === 'success'">
              <div class="login-flow">
                <div class="ok-icon">✓</div>
                <p>{{ loginMessage }}</p>
              </div>
            </template>
            <template v-else>
              <div class="login-flow">
                <div class="err-icon">!</div>
                <p class="err">{{ loginMessage }}</p>
                <div class="add-actions">
                  <button class="primary" @click="loginPhase = 'idle'">重试</button>
                  <button @click="cancelLogin">关闭</button>
                </div>
              </div>
            </template>
          </div>
        </div>
      </section>

      <section v-if="page === 'keys'">
        <div class="page-head">
          <div>
            <h2 class="page-title">API Key</h2>
            <p class="page-sub">推理接口调用时使用 Authorization: Bearer &lt;key&gt;</p>
          </div>
          <button class="tool primary" @click="addKeyDialog = true">＋ API Key</button>
        </div>

        <!-- 接入信息栏：调用方 Base URL 与接口路径 -->
        <div class="info-bar">
          <div class="info-line">
            <span class="info-label">Chat 接口</span>
            <code>/chat/completions</code>
            <button class="mini" @click="copyText('Chat 接口', '/chat/completions')">复制</button>
          </div>
          <div class="info-line">
            <span class="info-label">Base URL</span>
            <code>{{ apiBase }}</code>
            <button class="mini" @click="copyText('Base URL', apiBase)">复制</button>
          </div>
        </div>

        <div class="card table-card">
          <table>
            <thead><tr><th>名称</th><th>密钥</th><th>状态</th><th>调用次数</th><th>最近调用</th><th class="ta-r">操作</th></tr></thead>
            <tbody>
              <tr v-for="k in keys" :key="k.id">
                <td>{{ k.name || '—' }}</td>
                <td><code v-if="showKey[k.id]">{{ k.key }}</code><code v-else class="muted">{{ maskKey(k.key) }}</code>
                  <button class="mini" @click="showKey[k.id] = !showKey[k.id]">{{ showKey[k.id] ? '隐藏' : '显示' }}</button>
                </td>
                <td><span class="pill" :class="k.enable ? 'on' : 'off'">{{ k.enable ? '启用' : '停用' }}</span></td>
                <td><span class="usage-num">{{ k.total_requests }}</span></td>
                <td><span class="muted small">{{ k.last_used_at ? fmtTime(k.last_used_at) : '从未使用' }}</span></td>
                <td class="ta-r"><button class="danger" @click="deleteKey(k.key)">删除</button></td>
              </tr>
              <tr v-if="keys.length === 0"><td colspan="6" class="empty">暂无 API Key（推理接口当前对所有调用方开放）</td></tr>
            </tbody>
          </table>
        </div>

        <!-- 添加密钥弹窗：只需命名，密钥值自动生成 -->
        <div v-if="addKeyDialog" class="dialog-mask" @click.self="addKeyDialog = false">
          <div class="dialog">
            <h3>添加 API Key</h3>
            <p class="muted small">填写名称，密钥值自动生成（sk- 开头）</p>
            <input v-model="newKeyName" placeholder="名称，如 my-client" @keyup.enter="addKey" />
            <div class="add-actions">
              <button class="primary" :disabled="busy || !newKeyName.trim()" @click="addKey">创建</button>
              <button @click="addKeyDialog = false">取消</button>
            </div>
          </div>
        </div>
      </section>

      <section v-else-if="page === 'models'">
        <div class="models-head">
          <div>
            <h2 class="page-title">模型列表</h2>
            <p class="page-sub">按平台分卡片展示；一键刷新从上游拉取实时清单</p>
          </div>
          <button class="tool primary" :disabled="refreshBusy" @click="refreshModels">
            {{ refreshBusy ? '刷新中…' : '↻ 一键刷新' }}
          </button>
        </div>
        <p v-if="error" class="err banner">{{ error }}</p>
        <div v-for="(group, pi) in modelGroups" :key="pi" class="card provider-card">
          <div class="provider-head">
            <span class="pill src">{{ group.provider }}</span>
            <span class="badge">{{ group.items.length }} 个模型</span>
            <span class="badge on-badge">{{ group.items.filter(m => m.enable).length }} 启用</span>
          </div>
          <table>
            <thead><tr><th>公开名</th><th>实际模型</th><th>状态</th><th class="ta-r">操作</th></tr></thead>
            <tbody>
              <tr v-for="m in group.items" :key="m.name">
                <td><code>{{ m.name }}</code></td>
                <td><code class="muted">{{ m.actual }}</code></td>
                <td><span class="pill" :class="m.enable ? 'on' : 'off'">{{ m.enable ? '启用' : '停用' }}</span></td>
                <td class="ta-r"><button @click="toggleModel(m)">{{ m.enable ? '停用' : '启用' }}</button></td>
              </tr>
            </tbody>
          </table>
        </div>
        <div v-if="modelGroups.length === 0" class="card"><p class="empty">暂无模型，点上方「一键刷新」拉取</p></div>
      </section>
    </main>
  </div>
  <div v-if="copyTip" class="copy-tip">{{ copyTip }}</div>
</template>

<style>
:root {
  --bg: #f9fafb;
  --card: #ffffff;
  --muted: #f3f4f6;
  --border: #e5e7eb;
  --fg: #111827;
  --fg2: #6b7280;
  --primary: #111827;
  --primary-fg: #f9fafb;
  --accent: #2563eb;
  --ok: #059669;
  --err: #dc2626;
  --radius: 16px;
}
* { box-sizing: border-box; }
body { margin: 0; background: var(--bg); color: var(--fg); font-family: Inter, 'Noto Sans SC', system-ui, sans-serif; font-size: 14px; }
h1, h2, h3 { margin: 0; font-weight: 600; letter-spacing: -0.01em; }
code { background: var(--muted); padding: 2px 8px; border-radius: 6px; font-size: 12.5px; }
code.muted { color: var(--fg2); }

/* 登录 */
.login-page { min-height: 100svh; display: flex; align-items: center; justify-content: center; padding: 24px; }
.login-wrap { width: 100%; max-width: 360px; animation: fade-up .35s ease; }
@keyframes fade-up { from { opacity: 0; transform: translateY(12px); } to { opacity: 1; transform: none; } }
.login-head { text-align: center; margin-bottom: 24px; }
.login-icon { width: 44px; height: 44px; margin: 0 auto 12px; display: grid; place-items: center;
  background: var(--primary); color: var(--primary-fg); border-radius: 14px; font-size: 18px; }
.login-head h1 { font-size: 18px; }
.login-head p { margin: 4px 0 0; color: var(--fg2); font-size: 12px; }
.login-card { background: var(--muted); border-radius: 24px; padding: 20px; }
.login-card label { display: block; font-size: 11px; color: var(--fg2); margin-bottom: 6px; }
.login-card input {
  width: 100%; padding: 9px 12px; margin-bottom: 14px; font-size: 14px;
  border: 1px solid var(--border); border-radius: 10px; background: var(--card); color: var(--fg);
}
.login-card button {
  width: 100%; padding: 10px; font-size: 14px; font-weight: 500;
  background: var(--primary); color: var(--primary-fg); border: none; border-radius: 10px; cursor: pointer;
}
.login-card button:hover { opacity: .9; }
.hint { margin: 12px 0 0; font-size: 11px; color: var(--fg2); text-align: center; }
.err { color: var(--err); font-size: 12.5px; margin: 8px 0 0; }
.err.banner { background: #fef2f2; border: 1px solid #fecaca; border-radius: 10px; padding: 10px 14px; }

/* 主布局 */
.shell { display: flex; min-height: 100svh; }
.sidebar { width: 220px; background: var(--card); border-right: 1px solid var(--border);
  display: flex; flex-direction: column; padding: 16px 12px; }
.brand { display: flex; align-items: center; gap: 10px; padding: 4px 8px 16px; }
.brand-icon { width: 34px; height: 34px; display: grid; place-items: center;
  background: var(--primary); color: var(--primary-fg); border-radius: 10px; font-size: 14px; }
.brand-name { font-weight: 600; font-size: 14px; }
.brand-sub { font-size: 11px; color: var(--fg2); }
.sidebar nav { display: flex; flex-direction: column; gap: 4px; }
.sidebar nav button {
  text-align: left; padding: 9px 12px; border: none; background: none; border-radius: 10px;
  font-size: 13.5px; color: var(--fg2); cursor: pointer;
}
.sidebar nav button:hover { background: var(--muted); color: var(--fg); }
.sidebar nav button.active { background: var(--muted); color: var(--fg); font-weight: 500; }
.sidebar-foot { margin-top: auto; padding: 8px; }
.link { background: none; border: none; color: var(--fg2); font-size: 13px; cursor: pointer; padding: 0; }
.link:hover { color: var(--fg); }

.main { flex: 1; padding: 20px 28px; min-width: 0; }
.topbar { display: flex; align-items: center; justify-content: space-between; margin-bottom: 16px; }
.topbar h2 { font-size: 18px; }
.badge-group { display: flex; gap: 8px; }
.badge { background: var(--card); border: 1px solid var(--border); border-radius: 999px;
  padding: 4px 12px; font-size: 12px; color: var(--fg2); }

.card { background: var(--card); border: 1px solid var(--border); border-radius: var(--radius);
  padding: 18px 20px; margin-bottom: 16px; }
.card-head { margin-bottom: 12px; }
.card-head h3 { font-size: 15px; }
.card-head p { margin: 4px 0 0; font-size: 12px; color: var(--fg2); }
table { width: 100%; border-collapse: collapse; }
th { text-align: left; font-weight: 500; font-size: 12px; color: var(--fg2);
  padding: 8px 10px; border-bottom: 1px solid var(--border); }
td { padding: 10px; border-bottom: 1px solid var(--border); font-size: 13.5px; }
tbody tr:last-child td { border-bottom: none; }
.ta-r { text-align: right; }
.empty { text-align: center; color: var(--fg2); }
button {
  padding: 6px 14px; font-size: 13px; border-radius: 8px; cursor: pointer;
  border: 1px solid var(--border); background: var(--card); color: var(--fg);
}
button:hover { background: var(--muted); }
button.danger { color: var(--err); border-color: #fecaca; }
button.danger:hover { background: #fef2f2; }
button.mini { padding: 2px 8px; font-size: 11px; margin-left: 6px; border-radius: 6px; }
button:disabled { opacity: .5; cursor: default; }
.add-row { display: flex; gap: 8px; margin-top: 14px; }
.add-row input { flex: 1; padding: 8px 12px; font-size: 13.5px;
  border: 1px solid var(--border); border-radius: 10px; background: var(--muted); color: var(--fg); }
.add-col { margin-top: 14px; display: flex; flex-direction: column; gap: 8px; }
.row2 { display: flex; gap: 8px; }
.row2 select, .row2 input { flex: 1; padding: 8px 12px; font-size: 13.5px;
  border: 1px solid var(--border); border-radius: 10px; background: var(--muted); color: var(--fg); }
textarea { width: 100%; padding: 10px 12px; font-size: 13px; font-family: ui-monospace, monospace;
  border: 1px solid var(--border); border-radius: 10px; background: var(--muted); color: var(--fg); resize: vertical; }
.add-col > button { align-self: flex-start; padding: 8px 18px; }
.login-flow { display: flex; flex-direction: column; align-items: center; gap: 10px; padding: 12px 0; }
.spinner { width: 28px; height: 28px; border: 3px solid var(--border); border-top-color: var(--accent);
  border-radius: 999px; animation: spin .8s linear infinite; }
@keyframes spin { to { transform: rotate(360deg); } }
.ok-icon, .err-icon { width: 40px; height: 40px; border-radius: 999px; display: grid; place-items: center;
  font-size: 18px; font-weight: 700; }
.ok-icon { background: #ecfdf5; color: var(--ok); }
.err-icon { background: #fef2f2; color: var(--err); }
.auth-link { color: var(--accent); font-size: 13px; text-decoration: none; }
.callback-url { display: block; max-width: 100%; overflow-wrap: anywhere; font-size: 11px; }
.auth-link:hover { text-decoration: underline; }
.dialog-mask { position: fixed; inset: 0; background: rgba(15,17,21,.45); display: grid; place-items: center; z-index: 50; }
.dialog { background: var(--card); border-radius: 18px; padding: 22px; width: 100%; max-width: 380px;
  box-shadow: 0 8px 32px rgba(0,0,0,.18); }
.dialog h3 { font-size: 15px; margin-bottom: 4px; }
.dialog input { width: 100%; padding: 9px 12px; margin: 12px 0 14px; font-size: 14px;
  border: 1px solid var(--border); border-radius: 10px; background: var(--muted); color: var(--fg); }
.credits { display: inline-flex; align-items: center; gap: 6px; }
.credits-num { font-weight: 600; font-variant-numeric: tabular-nums; }
.credits-num.low { color: #d97706; }
.mini-pill { padding: 1px 8px; font-size: 10px; }
.info-bar { background: var(--muted); border-radius: 18px; padding: 12px 16px; margin-bottom: 14px;
  display: flex; flex-direction: column; gap: 8px; }
.info-line { display: flex; align-items: center; gap: 10px; }
.info-label { font-size: 12px; color: var(--fg2); width: 72px; flex-shrink: 0; }
.info-line code { font-size: 13px; }
.copy-tip { position: fixed; bottom: 24px; left: 50%; transform: translateX(-50%);
  background: var(--primary); color: var(--primary-fg); padding: 8px 18px; border-radius: 999px;
  font-size: 13px; z-index: 60; box-shadow: 0 4px 16px rgba(0,0,0,.2); }
.pill { display: inline-block; padding: 2px 10px; border-radius: 999px; font-size: 12px; }
.pill.on { background: #ecfdf5; color: var(--ok); }
.pill.off { background: var(--muted); color: var(--fg2); }
.pill.src { background: #eff6ff; color: var(--accent); }

/* 账号仪表盘 */
.page-head { display: flex; align-items: flex-start; justify-content: space-between; margin-bottom: 16px; }
.page-title { font-size: 20px; }
.page-sub { margin: 4px 0 0; font-size: 12.5px; color: var(--fg2); }
.toolbar { display: flex; gap: 8px; }
.tool { padding: 8px 16px; border-radius: 999px; }
.tool.primary { background: var(--primary); color: var(--primary-fg); border-color: var(--primary); }
.tool.primary:hover { opacity: .88; background: var(--primary); }
.filter-bar { background: var(--muted); border-radius: 18px; padding: 12px 14px;
  display: flex; gap: 12px; align-items: center; flex-wrap: wrap; margin-bottom: 14px; }
.search { flex: 1; min-width: 220px; padding: 9px 14px; font-size: 13.5px;
  border: 1px solid var(--border); border-radius: 12px; background: var(--card); color: var(--fg); }
.filter-group { display: flex; gap: 6px; align-items: center; flex-wrap: wrap; }
.filter-label { font-size: 11px; color: var(--fg2); }
.chip { padding: 5px 12px; border-radius: 999px; font-size: 12px; display: inline-flex; align-items: center; gap: 4px; }
.chip.active { background: var(--primary); color: var(--primary-fg); border-color: var(--primary); }
.chip-n { opacity: .7; font-variant-numeric: tabular-nums; }
.table-card { padding: 6px 0 0; overflow: hidden; }
.acc-cell { display: flex; align-items: center; gap: 10px; }
.avatar { width: 30px; height: 30px; border-radius: 999px; background: var(--primary);
  color: var(--primary-fg); display: grid; place-items: center; font-size: 12px; font-weight: 600; flex-shrink: 0; }
.acc-title { font-weight: 500; font-size: 14px; }
.acc-sub { display: flex; gap: 6px; align-items: center; margin-top: 2px; }
.realm { font-size: 10.5px; color: var(--fg2); }
.status { display: inline-flex; align-items: center; gap: 6px; font-size: 13px; }
.dot { width: 8px; height: 8px; border-radius: 999px; display: inline-block; }
.mono { font-family: ui-monospace, monospace; }
.perm { color: var(--ok); font-size: 12.5px; }
.expiry { width: 150px; }
.expiry-text { font-size: 11.5px; font-weight: 500; margin-bottom: 4px; font-variant-numeric: tabular-nums; }
.bar { height: 6px; background: var(--border); border-radius: 999px; overflow: hidden; }
.bar-fill { height: 100%; border-radius: 999px; transition: width .3s; }
.add-card { margin-top: 14px; }
.add-actions { display: flex; gap: 8px; }
button.primary { background: var(--primary); color: var(--primary-fg); border-color: var(--primary); }
button.primary:hover { background: var(--primary); opacity: .88; }
.usage-num { font-variant-numeric: tabular-nums; font-weight: 500; }
.small { font-size: 12px; }
.models-head { display: flex; align-items: flex-start; justify-content: space-between; margin-bottom: 14px; }
.provider-card { margin-bottom: 14px; }
.provider-head { display: flex; gap: 10px; align-items: center; padding: 4px 0 12px; }
.on-badge { background: #ecfdf5; color: var(--ok); border-color: #a7f3d0; }
.stat-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(180px, 1fr)); gap: 12px; margin-bottom: 14px; }
.stat-card { background: var(--muted); border-radius: 18px; padding: 16px 18px; }
.stat-label { font-size: 12px; color: var(--fg2); }
.stat-num { font-size: 26px; font-weight: 700; margin-top: 4px; font-variant-numeric: tabular-nums; }
.stat-sub { font-size: 11.5px; color: var(--fg2); margin-top: 2px; }
.trend-card { margin-bottom: 14px; }
.trend { display: flex; gap: 6px; align-items: flex-end; height: 140px; padding: 10px 4px 0; }
.trend-col { flex: 1; display: flex; flex-direction: column; align-items: center; justify-content: flex-end; height: 100%; }
.trend-bar { width: 100%; max-width: 42px; background: var(--primary); border-radius: 6px 6px 0 0; min-height: 2px; }
.trend-day { font-size: 10px; color: var(--fg2); margin-top: 6px; }
.pager { display: flex; gap: 12px; align-items: center; margin-top: 12px; }
</style>
