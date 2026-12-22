/**
 * 用户管理 API 封装：与后端 /api/v1/users 接口字段保持一致。
 */
import { api } from './client'

/** 用户视图（不含密码哈希）。 */
export interface User {
  id: number
  username: string
  role: 'admin' | 'user' | string
  disabled: boolean
  createdAt: number
  updatedAt: number
}

/** 创建用户请求体。 */
export interface CreateUserBody {
  username: string
  password: string
  role?: string
}

/** 更新用户请求体（字段可选）。 */
export interface UpdateUserBody {
  role?: string
  disabled?: boolean
}

/** 修改/重置密码请求体。 */
export interface ChangePasswordBody {
  currentPassword?: string
  newPassword: string
}

/** 列出全部用户（仅管理员）。 */
export async function listUsers(): Promise<User[]> {
  const resp = await api<{ users: User[] }>('GET', '/api/v1/users')
  return resp.users ?? []
}

/** 创建用户（仅管理员）。 */
export async function createUser(body: CreateUserBody): Promise<User> {
  const resp = await api<{ user: User }>('POST', '/api/v1/users', body)
  return resp.user
}

/** 更新用户角色或禁用状态（仅管理员）。 */
export async function updateUser(id: number, body: UpdateUserBody): Promise<User> {
  const resp = await api<{ user: User }>('PATCH', `/api/v1/users/${id}`, body)
  return resp.user
}

/** 删除用户（仅管理员）。 */
export async function deleteUser(id: number): Promise<void> {
  await api<void>('DELETE', `/api/v1/users/${id}`)
}

/** 修改密码：用户自改需传 currentPassword；管理员重置他人只传 newPassword。 */
export async function changePassword(userId: number, body: ChangePasswordBody): Promise<void> {
  await api<void>('POST', `/api/v1/users/${userId}/password`, body)
}
