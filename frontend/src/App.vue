<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { api, getAdminKey, setAdminKey, type AdminState, type APIKey, type ModelEntry } from './api'

const adminKeyInput = ref(getAdminKey())
const loggedIn = ref(false)
const state = ref<AdminState | null>(null)
const error = ref('')
const newKeyName = ref('')
const newKeyValue = ref('')

async function load() {
  error.value = ''
  try {
    state.value = await api.getState()
    loggedIn.value = true
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e)
    loggedIn.value = false
  }
}

async function login() {
  setAdminKey(adminKeyInput.value.trim())
  await load()
}

async function addKey() {
  error.value = ''
  try {
    await api.addKey(newKeyName.value.trim(), newKeyValue.value.trim())
    newKeyName.value = ''
    newKeyValue.value = ''
    await load()
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e)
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

function keys(): APIKey[] {
  return state.value?.api_keys ?? []
}
function models(): ModelEntry[] {
  return state.value?.models ?? []
}

onMounted(load)
</script>

<template>
  <div class="app">
    <h1>all2api 管理面板</h1>

    <div v-if="!loggedIn" class="card">
      <h2>管理员登录</h2>
      <label>管理密钥（X-Admin-Key）</label>
      <input v-model="adminKeyInput" type="password" placeholder="留空表示本机免鉴权" @keyup.enter="login" />
      <button @click="login">进入</button>
      <p v-if="error" class="err">{{ error }}</p>
    </div>

    <template v-else>
      <div class="card">
        <h2>API Keys</h2>
        <table>
          <thead><tr><th>名称</th><th>密钥</th><th>状态</th><th></th></tr></thead>
          <tbody>
            <tr v-for="k in keys()" :key="k.id">
              <td>{{ k.name || '-' }}</td>
              <td><code>{{ k.key }}</code></td>
              <td>{{ k.enable ? '启用' : '停用' }}</td>
              <td><button class="danger" @click="deleteKey(k.key)">删除</button></td>
            </tr>
            <tr v-if="keys().length === 0"><td colspan="4" class="empty">暂无密钥（推理接口当前不鉴权）</td></tr>
          </tbody>
        </table>
        <div class="row">
          <input v-model="newKeyName" placeholder="名称" />
          <input v-model="newKeyValue" placeholder="密钥值（如 sk-...）" />
          <button @click="addKey">添加</button>
        </div>
      </div>

      <div class="card">
        <h2>模型</h2>
        <table>
          <thead><tr><th>公开名</th><th>Provider</th><th>实际模型</th><th>状态</th><th></th></tr></thead>
          <tbody>
            <tr v-for="m in models()" :key="m.name">
              <td><code>{{ m.name }}</code></td>
              <td>{{ m.provider }}</td>
              <td><code>{{ m.actual }}</code></td>
              <td>{{ m.enable ? '启用' : '停用' }}</td>
              <td><button @click="toggleModel(m)">{{ m.enable ? '停用' : '启用' }}</button></td>
            </tr>
          </tbody>
        </table>
      </div>

      <p v-if="error" class="err">{{ error }}</p>
      <button class="link" @click="loggedIn = false">退出登录</button>
    </template>
  </div>
</template>

<style>
body { margin: 0; background: #0f1115; color: #e6e8ee; font-family: system-ui, sans-serif; }
.app { max-width: 860px; margin: 0 auto; padding: 24px; }
h1 { font-size: 22px; }
.card { background: #171a21; border: 1px solid #262b36; border-radius: 10px; padding: 16px 20px; margin-bottom: 16px; }
h2 { font-size: 16px; margin: 4px 0 12px; }
table { width: 100%; border-collapse: collapse; font-size: 14px; }
th, td { text-align: left; padding: 8px 10px; border-bottom: 1px solid #262b36; }
th { color: #9aa3b2; font-weight: 500; }
code { background: #20242e; padding: 2px 6px; border-radius: 4px; font-size: 13px; }
input, button {
  background: #20242e; color: #e6e8ee; border: 1px solid #333a47;
  border-radius: 6px; padding: 7px 12px; font-size: 14px;
}
button { cursor: pointer; }
button:hover { background: #2a3040; }
button.danger { color: #ff7b7b; border-color: #58333a; }
button.link { background: none; border: none; color: #7aa2ff; padding: 0; }
.row { display: flex; gap: 8px; margin-top: 12px; }
.row input { flex: 1; }
.empty { color: #6b7280; text-align: center; }
.err { color: #ff7b7b; }
label { display: block; color: #9aa3b2; font-size: 13px; margin-bottom: 6px; }
input { width: 100%; box-sizing: border-box; margin-bottom: 10px; }
</style>
