/**
 * 应用管理 API 封装：与后端 /api/v1/apps* 接口对应。
 */
import { api, ApiError, getCsrfToken } from './client'

/** 应用入口定义（iframe 应用在桌面窗口内打开 /apps/<id><path>）。 */
export interface AppEntry {
  type: string
  path: string
}

/** 应用视图（与后端 AppView JSON 字段一致）。 */
export interface AppView {
  id: string
  name: string
  version: string
  description: string
  icon: string
  publisher: string
  entry: AppEntry
  status: string
  autostart: boolean
  allowedUserIds: number[]
}

/** 更新应用自启/授权请求体。 */
export interface AppUpdate {
  autostart?: boolean
  allowedUserIds?: number[]
}

/** 列出当前用户可见的应用。 */
export async function listApps(): Promise<AppView[]> {
  const resp = await api<{ apps: AppView[] }>('GET', '/api/v1/apps')
  return resp.apps ?? []
}

/**
 * 上传 .opkg 应用包并安装（multipart 字段 package）。
 * 直接使用 fetch + FormData，手动附加 CSRF 头并解析错误信封。
 */
export async function installApp(file: File): Promise<AppView> {
  const form = new FormData()
  form.append('package', file)
  const headers: Record<string, string> = {}
  const token = getCsrfToken()
  if (token) headers['X-CSRF-Token'] = token
  const resp = await fetch('/api/v1/apps/install', {
    method: 'POST',
    body: form,
    headers,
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
  const payload = data as { app: AppView } | null
  if (!payload?.app) {
    throw new ApiError(resp.status, 'APP_PACKAGE_INVALID', 'invalid install response')
  }
  return payload.app
}

/** 卸载应用；deleteData=true 时同时删除应用数据目录。 */
export async function uninstallApp(id: string, deleteData = false): Promise<void> {
  await api<void>('DELETE', `/api/v1/apps/${encodeURIComponent(id)}?deleteData=${deleteData ? 'true' : 'false'}`)
}

/** 启动服务应用。 */
export async function startApp(id: string): Promise<void> {
  await api<void>('POST', `/api/v1/apps/${encodeURIComponent(id)}/start`)
}

/** 停止服务应用。 */
export async function stopApp(id: string): Promise<void> {
  await api<void>('POST', `/api/v1/apps/${encodeURIComponent(id)}/stop`)
}

/** 重启服务应用。 */
export async function restartApp(id: string): Promise<void> {
  await api<void>('POST', `/api/v1/apps/${encodeURIComponent(id)}/restart`)
}

/** 更新应用自启/授权用户。 */
export async function updateApp(id: string, patch: AppUpdate): Promise<AppView> {
  const resp = await api<{ app: AppView }>('PATCH', `/api/v1/apps/${encodeURIComponent(id)}`, patch)
  return resp.app
}

/** 获取应用日志行。 */
export async function getAppLogs(id: string, lines = 200): Promise<string[]> {
  const resp = await api<{ lines: string[] }>(
    'GET',
    `/api/v1/apps/${encodeURIComponent(id)}/logs?lines=${lines}`,
  )
  return resp.lines ?? []
}
