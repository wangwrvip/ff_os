/**
 * 文件管理 API 封装：与后端 /api/v1/files/* 与 /api/v1/file-roots 接口对应。
 */
import { api, ApiError, getCsrfToken } from './client'

/** 文件根（access 为 rw 或 ro）。 */
export interface FileRoot {
  id: number
  name: string
  path: string
  access: 'rw' | 'ro' | string
}

/** 目录项（列表、stat、搜索结果共用）。 */
export interface FileItem {
  name: string
  type: 'file' | 'dir' | 'symlink' | string
  size: number
  mtime: number
}

/** 分页目录列表结果。 */
export interface FileListResult {
  items: FileItem[]
  truncated: boolean
}

/** 搜索结果。 */
export interface SearchResult {
  items: FileItem[]
  truncated: boolean
}

/** 用户授权项。 */
export interface RootGrant {
  rootId: number
  access: 'rw' | 'ro'
}

/** 构造带查询参数的接口路径。 */
function withQuery(path: string, params: Record<string, string | number | undefined>): string {
  const query = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined) query.set(key, String(value))
  }
  const qs = query.toString()
  return qs ? `${path}?${qs}` : path
}

/** 获取当前用户可访问的文件根。 */
export async function getMyRoots(): Promise<FileRoot[]> {
  const resp = await api<{ roots: FileRoot[] }>('GET', '/api/v1/files/roots')
  return resp.roots ?? []
}

/** 列出指定根与相对路径下的目录项（默认第 1 页）。 */
export async function listFiles(
  rootId: number,
  path: string,
  page = 1,
  pageSize?: number,
): Promise<FileListResult> {
  const url = withQuery('/api/v1/files/list', { rootId, path, page, pageSize })
  return api<FileListResult>('GET', url)
}

/** 获取单个路径的元信息。 */
export async function statFile(rootId: number, path: string): Promise<FileItem> {
  return api<FileItem>('GET', withQuery('/api/v1/files/stat', { rootId, path }))
}

/** 新建目录（path 为相对根的完整路径）。 */
export async function mkdir(rootId: number, path: string): Promise<void> {
  await api<void>('POST', '/api/v1/files/mkdir', { rootId, path })
}

/** 同目录重命名。 */
export async function renameFile(rootId: number, path: string, newName: string): Promise<void> {
  await api<void>('POST', '/api/v1/files/rename', { rootId, path, newName })
}

/** 同根复制（dst 为相对根的完整目标路径）。 */
export async function copyFile(rootId: number, src: string, dst: string): Promise<void> {
  await api<void>('POST', '/api/v1/files/copy', { rootId, src, dst })
}

/** 同根移动（dst 为相对根的完整目标路径）。 */
export async function moveFile(rootId: number, src: string, dst: string): Promise<void> {
  await api<void>('POST', '/api/v1/files/move', { rootId, src, dst })
}

/** 删除文件或目录；目录需要 recursive=true 才能删除非空内容。 */
export async function deleteFile(rootId: number, path: string, recursive: boolean): Promise<void> {
  await api<void>('POST', '/api/v1/files/delete', { rootId, path, recursive })
}

/**
 * 上传文件（multipart 字段 file）到目标目录。
 * 直接使用 fetch + FormData 以支持文件对象，并手动附加 CSRF 头与解析错误信封。
 * onProgress 在请求完成时回调 100（fetch 不提供上传进度事件）。
 */
export async function uploadFile(
  rootId: number,
  path: string,
  file: File,
  onProgress?: (percent: number) => void,
): Promise<void> {
  const form = new FormData()
  form.append('file', file)
  const headers: Record<string, string> = {}
  const token = getCsrfToken()
  if (token) headers['X-CSRF-Token'] = token
  const resp = await fetch(withQuery('/api/v1/files/upload', { rootId, path }), {
    method: 'POST',
    body: form,
    headers,
    credentials: 'same-origin',
  })
  const text = await resp.text()
  if (!resp.ok) {
    let code = 'HTTP_ERROR'
    let message = resp.statusText || 'request failed'
    try {
      const envelope = JSON.parse(text) as { error?: { code?: string; message?: string } }
      if (envelope.error?.code) code = envelope.error.code
      if (envelope.error?.message) message = envelope.error.message
    } catch {
      // 非 JSON 错误体，保留默认消息。
    }
    throw new ApiError(resp.status, code, message)
  }
  onProgress?.(100)
}

/** 在根内指定相对目录下按名称搜索。 */
export async function searchFiles(rootId: number, path: string, q: string): Promise<SearchResult> {
  return api<SearchResult>('GET', withQuery('/api/v1/files/search', { rootId, path, q }))
}

/** 构造文件下载地址（浏览器直接 GET，Cookie 会话鉴权）。 */
export function downloadUrl(rootId: number, path: string): string {
  return withQuery('/api/v1/files/download', { rootId, path })
}

/** 列出全部文件根（管理员）。 */
export async function getFileRoots(): Promise<FileRoot[]> {
  const resp = await api<{ roots: FileRoot[] }>('GET', '/api/v1/file-roots')
  return resp.roots ?? []
}

/** 新增文件根（管理员）。 */
export async function createFileRoot(name: string, path: string): Promise<FileRoot> {
  return api<FileRoot>('POST', '/api/v1/file-roots', { name, path })
}

/** 修改文件根名称或路径（管理员）。 */
export async function updateFileRoot(
  id: number,
  body: { name?: string; path?: string },
): Promise<FileRoot> {
  return api<FileRoot>('PATCH', `/api/v1/file-roots/${id}`, body)
}

/** 删除文件根（管理员）。 */
export async function deleteFileRoot(id: number): Promise<void> {
  await api<void>('DELETE', `/api/v1/file-roots/${id}`)
}

/** 查询用户当前的文件根授权（管理员）。 */
export async function getUserFileRoots(userId: number): Promise<RootGrant[]> {
  const resp = await api<{ roots: RootGrant[] }>('GET', `/api/v1/users/${userId}/file-roots`)
  return resp.roots ?? []
}

/** 覆盖设置用户可访问的根与权限（管理员）。 */
export async function setUserFileRoots(userId: number, roots: RootGrant[]): Promise<void> {
  await api<void>('PUT', `/api/v1/users/${userId}/file-roots`, { roots })
}
