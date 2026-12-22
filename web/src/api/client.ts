/**
 * 统一 HTTP 客户端：注入 CSRF 头、解析错误信封并抛出 ApiError。
 */

/** HTTP 错误：携带状态码与后端语义错误码。 */
export class ApiError extends Error {
  status: number
  code: string

  constructor(status: number, code: string, message: string) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
  }
}

/** 当前会话的 CSRF token（由 auth store 设置）。 */
let csrfToken = ''

/** 设置（或清空）当前会话的 CSRF token。 */
export function setCsrfToken(token: string): void {
  csrfToken = token
}

/** 获取当前会话的 CSRF token（供上传等直接 fetch 的场景使用）。 */
export function getCsrfToken(): string {
  return csrfToken
}

/**
 * 发送 API 请求并解析 JSON 响应。
 * 非 GET 请求自动附加 X-CSRF-Token；错误响应抛出 ApiError。
 */
export async function api<T>(
  method: string,
  path: string,
  body?: unknown,
  init?: RequestInit,
): Promise<T> {
  const headers = new Headers(init?.headers)
  let payload: BodyInit | null | undefined = init?.body
  if (body !== undefined) {
    if (body instanceof FormData) {
      payload = body
    } else {
      if (!headers.has('Content-Type')) headers.set('Content-Type', 'application/json')
      payload = JSON.stringify(body)
    }
  }
  const upper = method.toUpperCase()
  if (upper !== 'GET' && upper !== 'HEAD' && csrfToken) {
    headers.set('X-CSRF-Token', csrfToken)
  }
  const resp = await fetch(path, {
    ...init,
    method: upper,
    headers,
    body: payload,
    credentials: 'same-origin',
  })
  const text = await resp.text()
  let data: unknown = null
  if (text) {
    try {
      data = JSON.parse(text)
    } catch {
      data = null
    }
  }
  if (!resp.ok) {
    const envelope = data as { error?: { code?: string; message?: string } } | null
    throw new ApiError(
      resp.status,
      envelope?.error?.code ?? 'HTTP_ERROR',
      envelope?.error?.message ?? (resp.statusText || 'request failed'),
    )
  }
  return data as T
}
