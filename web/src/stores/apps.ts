/**
 * 应用管理 store：维护已安装应用列表，并转换为桌面 AppDef。
 */
import { defineStore } from 'pinia'
import {
  listApps,
  installApp,
  uninstallApp,
  startApp,
  stopApp,
  restartApp,
  updateApp,
  getAppLogs,
  type AppView,
  type AppUpdate,
} from '../api/apps'
import type { AppDef } from '../apps/registry'

/** 已安装应用图标接口地址（后端从安装目录 manifest.icon 安全读取）。 */
export function appIconURL(id: string): string {
  return `/api/v1/apps/${encodeURIComponent(id)}/icon`
}

/**
 * 把后端 AppView 转为桌面可安装的 iframe AppDef。
 * id 统一加 "app:" 前缀避免与内置应用冲突；entry.path 为 "/" 时 URL 保留尾斜杠，
 * 保证应用内相对资源解析在 /apps/<id>/ 之下。
 */
export function getIframeAppDef(app: AppView): AppDef {
  const entryPath = app.entry?.path || '/'
  const suffix = entryPath === '/' ? '/' : entryPath.startsWith('/') ? entryPath : `/${entryPath}`
  return {
    id: `app:${app.id}`,
    title: app.name,
    icon: app.icon || '🧩',
    iconUrl: appIconURL(app.id),
    kind: app.entry?.type === 'url' ? 'url' : 'iframe',
    url: `/apps/${app.id}${suffix}`,
    defaultWidth: 960,
    defaultHeight: 620,
  }
}

/** 应用管理全局 store。 */
export const useAppsStore = defineStore('apps', {
  state: () => ({
    /** 当前用户可见的应用列表（后端已按权限过滤）。 */
    apps: [] as AppView[],
    /** 是否已完成至少一次加载。 */
    loaded: false,
  }),
  getters: {
    /** 暴露转换函数，便于组件/测试通过 store 访问。 */
    getIframeAppDef: () => getIframeAppDef,
  },
  actions: {
    /** 加载应用列表。 */
    async load(): Promise<void> {
      this.apps = await listApps()
      this.loaded = true
    },
    /** 安装应用包并刷新列表。 */
    async install(file: File): Promise<AppView> {
      const app = await installApp(file)
      await this.load()
      return app
    },
    /** 卸载应用并刷新列表。 */
    async uninstall(id: string, deleteData = false): Promise<void> {
      await uninstallApp(id, deleteData)
      await this.load()
    },
    /** 启动服务应用并刷新列表（状态可能变化）。 */
    async start(id: string): Promise<void> {
      await startApp(id)
      await this.load()
    },
    /** 停止服务应用并刷新列表。 */
    async stop(id: string): Promise<void> {
      await stopApp(id)
      await this.load()
    },
    /** 重启服务应用并刷新列表。 */
    async restart(id: string): Promise<void> {
      await restartApp(id)
      await this.load()
    },
    /** 更新应用设置并刷新列表。 */
    async update(id: string, patch: AppUpdate): Promise<void> {
      await updateApp(id, patch)
      await this.load()
    },
    /** 获取应用日志行。 */
    async logs(id: string, lines = 200): Promise<string[]> {
      return getAppLogs(id, lines)
    },
  },
})
