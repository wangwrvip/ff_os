import type { Component } from 'vue'
import { BUILTIN_APPS as ENABLED_BUILTIN_APPS, ENABLED_INTERNAL_APP_IDS } from 'virtual:ffos-internal-apps'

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
 * 内置应用列表：由构建插件 web/build/internal-apps.ts 按 internal/internalapps/apps.json 生成，
 * 只包含本次构建（环境变量 FFOS_APPS）启用的应用，未启用应用的视图不会进入产物。
 * 顺序同时决定桌面图标与开始菜单的顺序。
 */
export const BUILTIN_APPS: AppDef[] = ENABLED_BUILTIN_APPS

/**
 * 获取当前角色可见的应用列表（内置应用 + 已安装应用）。
 * 参数 role: 当前用户角色（admin/user）；installed: 由应用中心加载的 iframe 应用。
 * 返回按 adminOnly 过滤后的新数组，不修改入参。
 */
export function getApps(role: string, installed: AppDef[] = []): AppDef[] {
  return [...BUILTIN_APPS, ...installed].filter((app) => !app.adminOnly || role === 'admin')
}

/**
 * 判断某个内部应用是否编入了本次构建。
 * 用途：跨应用的页面用它隐藏依赖了未编入应用的入口（例如系统设置里的文件空间页签依赖文件管理，
 *       桌面加载已安装应用依赖应用中心）。
 * 参数：id — 内部应用 ID，如 'files'；清单外的 ID 一律视为未启用。
 * 返回：该应用编入了本次构建时为 true。
 * 注意：每次调用都读取构建期常量，不做缓存；单元测试通过 mock 虚拟模块改变它的取值。
 */
export function isInternalAppEnabled(id: string): boolean {
  return ENABLED_INTERNAL_APP_IDS.includes(id)
}
