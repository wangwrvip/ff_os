import type { useWindowStore } from './windowStore'

/**
 * Host Bridge 消息协议版本。
 * 宿主与应用两侧必须携带相同的 v 值，避免未来协议升级时误解旧消息。
 */
export const VERSION = 1

/**
 * 宿主 → 应用 / 应用 → 宿主 的 postMessage 消息结构。
 * type 使用 osdir: 命名空间；v 为协议版本；其余字段按消息类型解释。
 */
export interface HostBridgeMessage {
  type: string
  v?: number
  /** 应用 id；应用发送消息时建议携带，便于在多个 iframe 窗口中定位目标窗口。 */
  appId?: string
  [key: string]: unknown
}

/**
 * 处理来自 iframe 应用的消息（仅宿主调用）。
 * 只接受来源窗口匹配且协议版本为 VERSION 的消息，防止其他窗口/子页面伪造消息。
 * 支持的消息：
 * - osdir:window.setTitle { title }：更新窗口标题；
 * - osdir:notify { text }（兼容 message）：发送桌面通知；
 * - osdir:resize { width, height }：建议窗口尺寸（最小 320x200）；
 * - osdir:open { url } 或 { appId, title? }：新标签打开 http(s) 链接或打开已安装应用入口。
 * 参数 sourceWindow: 发出事件的 iframe 的 contentWindow；event: message 事件；
 * wm: 窗口管理器 store；notify: 通知回调。
 * 返回 true 表示消息被识别并处理；来源不匹配、版本错误、未知类型或字段非法返回 false 且无副作用。
 */
export function handleAppMessage(
  sourceWindow: Window | null,
  event: MessageEvent,
  wm: ReturnType<typeof useWindowStore>,
  notify: (msg: string) => void,
): boolean {
  // 来源校验：只信任该 iframe 发来的消息。
  if (!sourceWindow || event.source !== sourceWindow) return false
  const raw = event.data
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return false
  const data = raw as HostBridgeMessage
  if (data.v !== VERSION) return false
  if (typeof data.type !== 'string') return false

  switch (data.type) {
    case 'osdir:window.setTitle': {
      if (typeof data.title !== 'string' || data.title.trim() === '') return false
      const targetId = resolveTargetWindowId(wm, data.appId)
      if (!targetId) return false
      wm.setTitle(targetId, data.title)
      return true
    }
    case 'osdir:notify': {
      const text = typeof data.text === 'string' ? data.text : typeof data.message === 'string' ? data.message : ''
      if (text.trim() === '') return false
      notify(text)
      return true
    }
    case 'osdir:resize': {
      if (typeof data.width !== 'number' || typeof data.height !== 'number') return false
      if (!Number.isFinite(data.width) || !Number.isFinite(data.height)) return false
      const targetId = resolveTargetWindowId(wm, data.appId)
      if (!targetId) return false
      // 最小尺寸限制由 windowStore.resize 统一处理（320x200）。
      wm.resize(targetId, data.width, data.height)
      return true
    }
    case 'osdir:open': {
      if (typeof data.url === 'string' && data.url !== '') {
        if (!isSafeOpenUrl(data.url)) return false
        window.open(data.url, '_blank', 'noopener,noreferrer')
        return true
      }
      if (typeof data.appId === 'string' && /^[a-zA-Z0-9_.-]{1,64}$/.test(data.appId)) {
        const title = typeof data.title === 'string' && data.title !== '' ? data.title : data.appId
        wm.open(
          {
            id: `app:${data.appId}`,
            title,
            icon: '🧩',
            kind: 'iframe',
            url: `/apps/${data.appId}/`,
          },
          { title },
        )
        return true
      }
      return false
    }
    default:
      // 未知消息类型一律忽略，保证协议向前兼容。
      return false
  }
}

/**
 * 解析消息对应的目标窗口 id。
 * 优先按消息里的 appId 查找；未携带时回退到当前活动窗口（单窗口场景足够）。
 */
function resolveTargetWindowId(wm: ReturnType<typeof useWindowStore>, appId: unknown): string {
  if (typeof appId === 'string' && appId !== '') {
    // 已安装 iframe 应用窗口的 appId 带 "app:" 前缀，而 Host Bridge 协议中的 appId 为 manifest id，
    // 两种写法都尝试匹配，避免仅依赖当前活动窗口。
    const win = wm.windows.find((item) => item.appId === appId || item.appId === `app:${appId}`)
    if (win) return win.id
  }
  if (wm.activeId) return wm.activeId
  return wm.windows.length > 0 ? wm.windows[wm.windows.length - 1].id : ''
}

/** 校验 osdir:open 的 URL：只允许 http/https 与站内绝对路径，拒绝 javascript: 等协议。 */
function isSafeOpenUrl(url: string): boolean {
  if (url.startsWith('/') && !url.startsWith('//')) return true
  return /^https?:\/\//i.test(url)
}
