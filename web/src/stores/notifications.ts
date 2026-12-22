import { defineStore } from 'pinia'

/** 单条桌面通知：文本 + 创建时间（毫秒时间戳）。 */
export interface NotificationItem {
  id: number
  text: string
  createdAt: number
}

/** 通知列表最多保留条数，超出时丢弃最旧的条目。 */
export const MAX_NOTIFICATIONS = 50
/** 通知默认自动消失时间（毫秒）。 */
export const NOTIFICATION_TTL_MS = 5000

/**
 * 全局桌面通知状态：add（notify）后自动在 5 秒后移除，最多保留 50 条。
 */
export const useNotificationsStore = defineStore('notifications', {
  state: () => ({
    /** 当前通知列表（按添加顺序）。 */
    items: [] as NotificationItem[],
    /** 自增 id 生成器。 */
    nextId: 1,
  }),
  actions: {
    /**
     * 添加一条通知并安排自动移除。
     * 返回通知 id；durationMs 为 0 时不自动移除（测试或持久提示可用）。
     */
    notify(text: string, durationMs = NOTIFICATION_TTL_MS): number {
      const id = this.nextId++
      this.items.push({ id, text, createdAt: Date.now() })
      // 限制最大数量：只保留最新的 MAX_NOTIFICATIONS 条。
      if (this.items.length > MAX_NOTIFICATIONS) {
        this.items.splice(0, this.items.length - MAX_NOTIFICATIONS)
      }
      if (durationMs > 0) {
        const timer = setTimeout(() => {
          this.remove(id)
        }, durationMs)
        // Node 环境下 unref，避免定时器阻止测试进程/命令行进程退出。
        const maybeUnref = timer as unknown as { unref?: () => void }
        if (typeof maybeUnref.unref === 'function') maybeUnref.unref()
      }
      return id
    },
    /** 移除指定 id 的通知。 */
    remove(id: number): void {
      this.items = this.items.filter((item) => item.id !== id)
    },
    /** 清空全部通知。 */
    clear(): void {
      this.items = []
    },
  },
})
