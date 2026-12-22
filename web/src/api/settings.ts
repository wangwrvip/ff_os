/**
 * 系统设置 API 封装：白名单设置项的读取与更新（仅管理员）。
 */
import { api } from './client'

/** 设置项键值映射。 */
export type SettingsMap = Record<string, string>

/** 读取全部设置项（含默认值）。 */
export async function getSettings(): Promise<SettingsMap> {
  const resp = await api<{ settings: SettingsMap }>('GET', '/api/v1/settings')
  return resp.settings ?? {}
}

/** 更新设置项并返回更新后的完整设置。 */
export async function updateSettings(settings: SettingsMap): Promise<SettingsMap> {
  const resp = await api<{ settings: SettingsMap }>('PATCH', '/api/v1/settings', { settings })
  return resp.settings ?? {}
}
