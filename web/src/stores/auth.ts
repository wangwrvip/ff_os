import { defineStore } from 'pinia'
import { api, setCsrfToken } from '../api/client'

/** 当前登录用户摘要。 */
export interface AuthUser {
  id: number
  username: string
  role: string
}

/** 登录/初始化/me 接口的响应体。 */
export interface AuthResponse {
  user: AuthUser
  csrfToken: string
}

/** 全局认证状态：登录、初始化、会话用户与 CSRF token。 */
export const useAuthStore = defineStore('auth', {
  state: () => ({
    user: null as AuthUser | null,
    csrfToken: '',
    needsSetup: false,
    initialized: false,
  }),
  actions: {
    /** 应用认证响应并同步 CSRF token 到 HTTP 客户端。 */
    applyAuth(resp: AuthResponse): void {
      this.user = resp.user
      this.csrfToken = resp.csrfToken
      setCsrfToken(resp.csrfToken)
    },
    /** 应用启动时初始化：检查是否需要首次设置，并尝试恢复当前会话。 */
    async init(): Promise<void> {
      if (this.initialized) return
      try {
        const status = await api<{ needsSetup: boolean }>('GET', '/api/v1/setup/status')
        this.needsSetup = status.needsSetup
        if (!status.needsSetup) {
          try {
            const me = await api<AuthResponse>('GET', '/api/v1/auth/me')
            this.applyAuth(me)
          } catch {
            this.user = null
            this.csrfToken = ''
            setCsrfToken('')
          }
        }
      } catch {
        this.needsSetup = false
        this.user = null
      }
      this.initialized = true
    },
    /** 用户名密码登录。 */
    async login(username: string, password: string): Promise<void> {
      const resp = await api<AuthResponse>('POST', '/api/v1/auth/login', { username, password })
      this.applyAuth(resp)
      this.needsSetup = false
      this.initialized = true
    },
    /** 首次初始化管理员账号。 */
    async setup(token: string, username: string, password: string): Promise<void> {
      const resp = await api<AuthResponse>('POST', '/api/v1/setup', { token, username, password })
      this.applyAuth(resp)
      this.needsSetup = false
      this.initialized = true
    },
    /** 注销当前会话并清空本地认证状态。 */
    async logout(): Promise<void> {
      try {
        await api<void>('POST', '/api/v1/auth/logout')
      } finally {
        this.user = null
        this.csrfToken = ''
        setCsrfToken('')
      }
    },
  },
})
