import type { Component } from 'vue'
import FilesView from '../views/FilesView.vue'
import DeviceView from '../views/DeviceView.vue'
import MetricsView from '../views/MetricsView.vue'
import AppsView from '../views/AppsView.vue'
import SettingsView from '../views/SettingsView.vue'

/**
 * 桌面应用定义：统一描述原生视图与后续安装的 iframe 应用。
 * kind 为 native 时使用 component；为 iframe 时使用 url。
 */
export interface AppDef {
  /** 应用唯一标识（内置应用固定，安装应用为 manifest id）。 */
  id: string
  /** 桌面图标与窗口标题显示名。 */
  title: string
  /** 图标字符或 manifest 图标路径（内置应用使用简单字符/符号）。 */
  icon: string
  /** 已安装应用的图标图片地址（/api/v1/apps/<id>/icon）；内置应用为空。 */
  iconUrl?: string
  /** 渲染方式：native 渲染 Vue 组件，iframe 通过 AppSurface 加载统一网关地址，url 新标签打开。 */
  kind: 'native' | 'iframe' | 'url'
  /** 原生应用组件（仅 kind === 'native'）。 */
  component?: Component
  /** iframe 应用入口地址（仅 kind === 'iframe'，默认 /apps/<id>/）。 */
  url?: string
  /** 新窗口默认宽度（像素）。 */
  defaultWidth?: number
  /** 新窗口默认高度（像素）。 */
  defaultHeight?: number
  /** 为 true 时仅管理员角色可见（开始菜单/桌面图标过滤）。 */
  adminOnly?: boolean
}

/**
 * 内置应用列表：第一版核心功能五个入口。
 * 顺序同时决定桌面图标与开始菜单的顺序。
 */
export const BUILTIN_APPS: AppDef[] = [
  { id: 'files', title: '文件管理', icon: '📁', kind: 'native', component: FilesView, defaultWidth: 960, defaultHeight: 620 },
  { id: 'devices', title: '设备管理', icon: '🖥', kind: 'native', component: DeviceView, defaultWidth: 920, defaultHeight: 640 },
  { id: 'metrics', title: '状态监控', icon: '📈', kind: 'native', component: MetricsView, defaultWidth: 900, defaultHeight: 620 },
  { id: 'apps', title: '应用中心', icon: '🧩', kind: 'native', component: AppsView, defaultWidth: 900, defaultHeight: 620 },
  {
    id: 'settings',
    title: '系统设置',
    icon: '⚙',
    kind: 'native',
    component: SettingsView,
    defaultWidth: 920,
    defaultHeight: 640,
  },
]

/**
 * 获取当前角色可见的应用列表（内置应用 + 已安装应用）。
 * 参数 role: 当前用户角色（admin/user）；installed: 由应用中心加载的 iframe 应用。
 * 返回按 adminOnly 过滤后的新数组，不修改入参。
 */
export function getApps(role: string, installed: AppDef[] = []): AppDef[] {
  return [...BUILTIN_APPS, ...installed].filter((app) => !app.adminOnly || role === 'admin')
}
