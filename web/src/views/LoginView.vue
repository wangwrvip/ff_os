<script setup lang="ts">
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import { useAuthStore } from '../stores/auth'

const auth = useAuthStore()
const router = useRouter()
const token = ref('')
const username = ref('')
const password = ref('')
const error = ref('')
const submitting = ref(false)

/** 提交登录或首次初始化表单。 */
async function onSubmit(): Promise<void> {
  error.value = ''
  if (!username.value || !password.value || (auth.needsSetup && !token.value)) {
    error.value = '请填写完整信息'
    return
  }
  submitting.value = true
  try {
    if (auth.needsSetup) {
      await auth.setup(token.value, username.value, password.value)
    } else {
      await auth.login(username.value, password.value)
    }
    await router.push('/desktop')
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e)
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <main class="login-page">
    <form class="login-card" @submit.prevent="onSubmit">
      <h1>{{ auth.needsSetup ? '初始化 osdir' : '登录 osdir' }}</h1>
      <label v-if="auth.needsSetup">
        <span>初始化 token</span>
        <input v-model="token" data-testid="token" autocomplete="off" />
      </label>
      <label>
        <span>用户名</span>
        <input v-model="username" data-testid="username" autocomplete="username" />
      </label>
      <label>
        <span>密码</span>
        <input v-model="password" data-testid="password" type="password" autocomplete="current-password" />
      </label>
      <p v-if="error" class="error" data-testid="error">{{ error }}</p>
      <button type="submit" data-testid="submit" :disabled="submitting">
        {{ auth.needsSetup ? '创建管理员' : '登录' }}
      </button>
    </form>
  </main>
</template>

<style scoped>
.login-page {
  min-height: 100vh;
  display: flex;
  align-items: center;
  justify-content: center;
  background: #10151f;
  color: #e8edf5;
  font-family: system-ui, -apple-system, 'Segoe UI', sans-serif;
}
.login-card {
  width: 320px;
  padding: 28px;
  border-radius: 12px;
  background: #1a2230;
  display: flex;
  flex-direction: column;
  gap: 14px;
}
.login-card h1 {
  font-size: 20px;
  margin: 0 0 6px;
}
.login-card label {
  display: flex;
  flex-direction: column;
  gap: 6px;
  font-size: 13px;
}
.login-card input {
  padding: 9px 10px;
  border-radius: 6px;
  border: 1px solid #334155;
  background: #0f172a;
  color: #e8edf5;
}
.login-card button {
  padding: 10px;
  border-radius: 6px;
  border: 0;
  background: #3b82f6;
  color: white;
  cursor: pointer;
}
.login-card .error {
  color: #f87171;
  font-size: 12px;
  margin: 0;
}
</style>
