import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'
import { useAuthStore } from './auth'
import { api } from '../api/client'

// 构造最小 Response 替身。
function fakeResponse(body: unknown, status = 200): Response {
  const text = JSON.stringify(body)
  return {
    ok: status >= 200 && status < 300,
    status,
    statusText: '',
    text: async () => text,
  } as Response
}

describe('auth store', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })
  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('init 在无用户时设置 needsSetup 与 initialized', async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      if (url.endsWith('/api/v1/setup/status')) return fakeResponse({ needsSetup: true })
      return fakeResponse({ error: { code: 'AUTH_REQUIRED', message: 'auth' } }, 401)
    })
    vi.stubGlobal('fetch', fetchMock)
    const store = useAuthStore()
    await store.init()
    expect(store.needsSetup).toBe(true)
    expect(store.initialized).toBe(true)
  })

  it('login 成功设置 user/csrfToken 并让后续写请求带 CSRF 头', async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      if (url.endsWith('/api/v1/setup/status')) return fakeResponse({ needsSetup: false })
      if (url.endsWith('/api/v1/auth/me')) {
        return fakeResponse({ error: { code: 'AUTH_REQUIRED', message: 'auth' } }, 401)
      }
      if (url.endsWith('/api/v1/auth/login')) {
        return fakeResponse({
          user: { id: 1, username: 'admin', role: 'admin' },
          csrfToken: 'csrf-1',
        })
      }
      if (url.endsWith('/api/v1/after')) return fakeResponse({ ok: true })
      throw new Error('unexpected url ' + url)
    })
    vi.stubGlobal('fetch', fetchMock)
    const store = useAuthStore()
    await store.init()
    await store.login('admin', 'password123')
    expect(store.user?.username).toBe('admin')
    expect(store.csrfToken).toBe('csrf-1')
    await api('POST', '/api/v1/after', {})
    const lastCall = fetchMock.mock.calls[fetchMock.mock.calls.length - 1] as [string, RequestInit]
    const headers = new Headers(lastCall[1].headers)
    expect(headers.get('X-CSRF-Token')).toBe('csrf-1')
  })

  it('login 401 抛出错误且 user 保持 null', async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      if (url.endsWith('/api/v1/setup/status')) return fakeResponse({ needsSetup: false })
      if (url.endsWith('/api/v1/auth/me')) return fakeResponse({ error: { code: 'AUTH_REQUIRED', message: 'auth' } }, 401)
      if (url.endsWith('/api/v1/auth/login')) return fakeResponse({ error: { code: 'AUTH_INVALID', message: 'bad' } }, 401)
      throw new Error('unexpected url ' + url)
    })
    vi.stubGlobal('fetch', fetchMock)
    const store = useAuthStore()
    await store.init()
    await expect(store.login('admin', 'wrong')).rejects.toThrow()
    expect(store.user).toBeNull()
  })
})
