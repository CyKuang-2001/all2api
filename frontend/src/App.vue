<script setup lang="ts">
import { onMounted, ref, computed } from 'vue'
import { api, type AdminState, type APIKey, type ModelEntry, type ProviderAccount } from './api'
import { afterLogin, currentRoute, navigate, requireAuthRoute, type Route } from './router'

const loggedIn = ref(false)
const state = ref<AdminState | null>(null)
const error = ref('')
const busy = ref(false)
// 登录表单
const username = ref('admin')
const password = ref('')
// 密钥表单
const newKeyName = ref('')
const newKeyValue = ref('')
const page = ref<Route>('accounts')
const showKey = ref<Record<string, boolean>>({})
// 账号表单
const accProvider = ref('workbuddy')
const accName = ref('')
const accCredential = ref('')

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
    await api.addKey(newKeyName.value.trim(), newKeyValue.value.trim())
    newKeyName.value = ''
    newKeyValue.value = ''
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
    await api.addAccount(accProvider.value, accName.value.trim(), accCredential.value.trim())
    accName.value = ''
    accCredential.value = ''
    await load()
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e)
  } finally {
    busy.value = false
  }
}

async function deleteAccount(id: string) {
  error.value = ''
  try {
    await api.deleteAccount(id)
    await load()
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

function maskKey(key: string) {
  if (key.length <= 10) return key
  return key.slice(0, 6) + '••••••' + key.slice(-4)
}

onMounted(() => {
  // 初始路由：未登录 → #/login（requireAuthRoute 内部处理）
  page.value = requireAuthRoute(loggedIn.value) ?? 'login'
  window.addEventListener('hashchange', onHashChange)
  load()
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
        <button :class="{ active: page === 'accounts' }" @click="routeTo('accounts')">账号</button>
        <button :class="{ active: page === 'keys' }" @click="routeTo('keys')">API 密钥</button>
        <button :class="{ active: page === 'models' }" @click="routeTo('models')">模型</button>
      </nav>
      <div class="sidebar-foot">
        <button class="link" @click="logout">退出登录</button>
      </div>
    </aside>

    <main class="main">
      <header class="topbar">
        <h2>{{ page === 'keys' ? 'API 密钥' : page === 'models' ? '模型' : '上游账号' }}</h2>
        <span class="badge-group">
          <span class="badge">{{ accountCount }} 个账号</span>
          <span class="badge">{{ keyCount }} 个密钥</span>
          <span class="badge">{{ modelCount }} 个模型启用</span>
        </span>
      </header>

      <p v-if="error" class="err banner">{{ error }}</p>

      <section v-if="page === 'accounts'" class="card">
        <div class="card-head">
          <h3>上游账号</h3>
          <p>添加 WorkBuddy / CodeArts 账号凭据（JSON），保存后立即生效并自动注入可用模型</p>
        </div>
        <table>
          <thead><tr><th>名称</th><th>Provider</th><th>账号 ID</th><th>凭据</th><th class="ta-r">操作</th></tr></thead>
          <tbody>
            <tr v-for="a in accounts" :key="a.id">
              <td>{{ a.name || '—' }}</td>
              <td><span class="pill src">{{ a.provider }}</span></td>
              <td><code>{{ a.id }}</code></td>
              <td><code class="muted">{{ a.cred_digest }}</code></td>
              <td class="ta-r"><button class="danger" @click="deleteAccount(a.id)">删除</button></td>
            </tr>
            <tr v-if="accounts.length === 0"><td colspan="5" class="empty">暂无账号，在下方添加第一个</td></tr>
          </tbody>
        </table>
        <div class="add-col">
          <div class="row2">
            <select v-model="accProvider">
              <option value="workbuddy">WorkBuddy</option>
              <option value="codearts">CodeArts</option>
            </select>
            <input v-model="accName" placeholder="账号名称，如 主号" />
          </div>
          <textarea v-model="accCredential" rows="6" placeholder='粘贴凭据 JSON，如 {"accessToken":"...","uid":"...","domain":"www.codebuddy.cn"} 或 CodeArts session JSON / AK-SK'></textarea>
          <button :disabled="busy || !accCredential" @click="addAccount">添加账号</button>
        </div>
      </section>

      <section v-if="page === 'keys'" class="card">
        <div class="card-head">
          <h3>密钥列表</h3>
          <p>推理接口调用时使用 Authorization: Bearer &lt;key&gt;</p>
        </div>
        <table>
          <thead><tr><th>名称</th><th>密钥</th><th>状态</th><th class="ta-r">操作</th></tr></thead>
          <tbody>
            <tr v-for="k in keys" :key="k.id">
              <td>{{ k.name || '—' }}</td>
              <td><code v-if="showKey[k.id]">{{ k.key }}</code><code v-else class="muted">{{ maskKey(k.key) }}</code>
                <button class="mini" @click="showKey[k.id] = !showKey[k.id]">{{ showKey[k.id] ? '隐藏' : '显示' }}</button>
              </td>
              <td><span class="pill" :class="k.enable ? 'on' : 'off'">{{ k.enable ? '启用' : '停用' }}</span></td>
              <td class="ta-r"><button class="danger" @click="deleteKey(k.key)">删除</button></td>
            </tr>
            <tr v-if="keys.length === 0"><td colspan="4" class="empty">暂无密钥（推理接口当前对所有调用方开放）</td></tr>
          </tbody>
        </table>
        <div class="add-row">
          <input v-model="newKeyName" placeholder="名称，如 my-client" />
          <input v-model="newKeyValue" placeholder="密钥值，如 sk-my-0001" />
          <button :disabled="busy || !newKeyValue" @click="addKey">添加密钥</button>
        </div>
      </section>

      <section v-else class="card">
        <div class="card-head">
          <h3>模型列表</h3>
          <p>启用后才会出现在 /v1/models 并可被调用</p>
        </div>
        <table>
          <thead><tr><th>公开名</th><th>Provider</th><th>实际模型</th><th>状态</th><th class="ta-r">操作</th></tr></thead>
          <tbody>
            <tr v-for="m in models" :key="m.name">
              <td><code>{{ m.name }}</code></td>
              <td><span class="pill src">{{ m.provider }}</span></td>
              <td><code class="muted">{{ m.actual }}</code></td>
              <td><span class="pill" :class="m.enable ? 'on' : 'off'">{{ m.enable ? '启用' : '停用' }}</span></td>
              <td class="ta-r"><button @click="toggleModel(m)">{{ m.enable ? '停用' : '启用' }}</button></td>
            </tr>
            <tr v-if="models.length === 0"><td colspan="5" class="empty">暂无模型</td></tr>
          </tbody>
        </table>
      </section>
    </main>
  </div>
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

.main { flex: 1; padding: 20px 28px; max-width: 980px; }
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
.pill { display: inline-block; padding: 2px 10px; border-radius: 999px; font-size: 12px; }
.pill.on { background: #ecfdf5; color: var(--ok); }
.pill.off { background: var(--muted); color: var(--fg2); }
.pill.src { background: #eff6ff; color: var(--accent); }
</style>
