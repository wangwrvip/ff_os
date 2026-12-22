import { describe, it, expect, vi, afterEach } from 'vitest'
import { api, ApiError, setCsrfToken } from './client'

// 构造最小 Response 替身（只使用 client 实际读取的字段）。
function fakeResponse(body: unknown, status = 200): Response {
  const text = typeof body === 'string' ? body : JSON.stringify(body)
  return {
    ok: status >= 200 && status < 300,
    status,
    statusText: status === 200 ? 'OK' : 'Error',
    text: async () => text,
  } as Response
}

describe('api client', () => {
  afterEach(() => {
    vi.unstubAllGlobals()
    setCsrfToken('')
  })

  it('非 GET 请求自动附加 X-CSRF-Token 与 JSON Content-Type', async () => {
    setCsrfToken('t')
    const fetchMock = vi.fn().mockResolvedValue(fakeResponse({ ok: true }))
    vi.stubGlobal('fetch', fetchMock)
    await api('POST', '/api/v1/test', { a: 1 })
    const [, init] = fetchMock.mock.calls[0] as [string, RequestInit]
    expect(init.method).toBe('POST')
    const headers = new Headers(init.headers)
    expect(headers.get('X-CSRF-Token')).toBe('t')
    expect(headers.get('Content-Type')).toBe('application/json')
    expect(init.body).toBe('{"a":1}')
  })

  it('错误信封转换为 ApiError（含 status 与 code）', async () => {
    const fetchMock = vi.fn().mockResolvedValue(
      fakeResponse({ error: { code: 'BAD', message: 'x' } }, 400),
    )
    vi.stubGlobal('fetch', fetchMock)
    try {
      await api('GET', '/api/v1/x')
      throw new Error('expected rejection')
    } catch (e) {
      expect(e).toBeInstanceOf(ApiError)
      expect((e as ApiError).status).toBe(400)
      expect((e as ApiError).code).toBe('BAD')
      expect((e as ApiError).message).toBe('x')
    }
  })
})
