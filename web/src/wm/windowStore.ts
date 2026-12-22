import { defineStore } from 'pinia'
import type { AppDef } from '../apps/registry'

/** 窗口最小尺寸（像素），拖拽缩放时不得小于该值。 */
export const MIN_WINDOW_WIDTH = 320
export const MIN_WINDOW_HEIGHT = 200

/** 单个桌面窗口的完整状态（由窗口管理器统一维护）。 */
export interface WindowState {
  /** 窗口实例唯一 id（同一应用重复打开只保留一个实例）。 */
  id: string
  /** 来源应用 id。 */
  appId: string
  /** 渲染方式，与 AppDef.kind 一致。 */
  kind: 'native' | 'iframe'
  /** 标题栏显示标题，可被应用通过 Host Bridge 修改。 */
  title: string
  /** 标题栏/任务栏图标字符（无 iconUrl 时显示）。 */
  icon: string
  /** 已安装应用图标图片地址（可选）。 */
  iconUrl?: string
  /** iframe 应用地址（native 窗口为空）。 */
  url?: string
  /** 窗口左上角 x 坐标（像素）。 */
  x: number
  /** 窗口左上角 y 坐标（像素）。 */
  y: number
  /** 窗口宽度（像素）。 */
  width: number
  /** 窗口高度（像素）。 */
  height: number
  /** 层叠顺序，聚焦时递增到当前最大值 + 1。 */
  zIndex: number
  /** 是否最小化（最小化用 v-show 隐藏，保持内容挂载）。 */
  minimized: boolean
  /** 是否最大化（最大化时铺满桌面，不改变记录尺寸）。 */
  maximized: boolean
}

/** 打开窗口时可覆盖的少量字段（安装应用传入 manifest 的标题与入口）。 */
export interface OpenWindowExtra {
  url?: string
  title?: string
}

/**
 * 窗口管理器全局状态：维护窗口列表、当前活动窗口与层叠顺序。
 * 所有窗口操作均通过本 store 的 action 完成，视图层只读状态。
 */
export const useWindowStore = defineStore('windows', {
  state: () => ({
    /** 当前已打开的窗口（按打开顺序保存，层级由 zIndex 决定）。 */
    windows: [] as WindowState[],
    /** 当前活动窗口 id；无窗口或最小化后无可见窗口时为空串。 */
    activeId: '',
    /** 窗口实例自增序号，用于生成唯一 id。 */
    seq: 0,
  }),
  actions: {
    /** 计算当前所有窗口的最大 zIndex（没有窗口时返回 0）。 */
    topZ(): number {
      return this.windows.reduce((max, win) => Math.max(max, win.zIndex), 0)
    },
    /**
     * 打开应用窗口；同一 appId 已存在时只聚焦并置顶，不重复创建。
     * 新窗口默认居中并带少量偏移，避免完全重叠。
     */
    open(app: AppDef, extra?: OpenWindowExtra): string {
      // kind=url 的应用由桌面壳直接在新标签打开，不进入窗口管理器。
      if (app.kind === 'url') return ''
      const existing = this.windows.find((win) => win.appId === app.id)
      if (existing) {
        this.focus(existing.id)
        return existing.id
      }
      const width = app.defaultWidth ?? 720
      const height = app.defaultHeight ?? 480
      const seq = this.seq++
      // jsdom 或极小视口下 innerWidth 可能为 0，回退到常见桌面尺寸。
      const viewportWidth = typeof window !== 'undefined' && window.innerWidth > 0 ? window.innerWidth : 1280
      const viewportHeight = typeof window !== 'undefined' && window.innerHeight > 0 ? window.innerHeight : 720
      const offset = (seq % 6) * 24
      const id = `${app.id}-${seq + 1}`
      const win: WindowState = {
        id,
        appId: app.id,
        kind: app.kind,
        title: extra?.title ?? app.title,
        icon: app.icon,
        iconUrl: app.iconUrl,
        url: extra?.url ?? app.url,
        x: Math.max(0, Math.round((viewportWidth - width) / 2) + offset),
        y: Math.max(0, Math.round((viewportHeight - height) / 2) + offset),
        width,
        height,
        zIndex: this.topZ() + 1,
        minimized: false,
        maximized: false,
      }
      this.windows.push(win)
      this.activeId = id
      return id
    },
    /** 关闭指定窗口；若关闭的是活动窗口，则把活动焦点交给剩余可见窗口中最上层者。 */
    close(id: string): void {
      this.windows = this.windows.filter((win) => win.id !== id)
      if (this.activeId === id) {
        const visible = this.windows
          .filter((win) => !win.minimized)
          .sort((a, b) => b.zIndex - a.zIndex)
        this.activeId = visible.length > 0 ? visible[0].id : ''
      }
    },
    /** 聚焦指定窗口：取消最小化、设为活动窗口并置于最上层。 */
    focus(id: string): void {
      const win = this.windows.find((item) => item.id === id)
      if (!win) return
      win.minimized = false
      win.zIndex = this.topZ() + 1
      this.activeId = id
    },
    /** 最小化窗口；若它原本是活动窗口，则把活动状态让给最上层可见窗口。 */
    minimize(id: string): void {
      const win = this.windows.find((item) => item.id === id)
      if (!win) return
      win.minimized = true
      if (this.activeId === id) {
        const visible = this.windows
          .filter((item) => !item.minimized)
          .sort((a, b) => b.zIndex - a.zIndex)
        this.activeId = visible.length > 0 ? visible[0].id : ''
      }
    },
    /** 切换最大化状态（尺寸记录保持不变，仅影响渲染样式）。 */
    toggleMaximize(id: string): void {
      const win = this.windows.find((item) => item.id === id)
      if (!win) return
      win.maximized = !win.maximized
    },
    /** 移动窗口到指定坐标（限制在非负范围内，避免拖出左上边界）。 */
    move(id: string, x: number, y: number): void {
      const win = this.windows.find((item) => item.id === id)
      if (!win) return
      win.x = Math.max(0, Math.round(x))
      win.y = Math.max(0, Math.round(y))
    },
    /** 调整窗口尺寸，强制下限 320x200。 */
    resize(id: string, width: number, height: number): void {
      const win = this.windows.find((item) => item.id === id)
      if (!win) return
      win.width = Math.max(MIN_WINDOW_WIDTH, Math.round(width))
      win.height = Math.max(MIN_WINDOW_HEIGHT, Math.round(height))
    },
    /** 修改窗口标题（由 Host Bridge 的 ffos:window.setTitle 触发）。 */
    setTitle(id: string, title: string): void {
      const win = this.windows.find((item) => item.id === id)
      if (!win) return
      win.title = title
    },
    /** 从任务栏恢复最小化窗口并聚焦。 */
    restore(id: string): void {
      this.focus(id)
    },
  },
})
