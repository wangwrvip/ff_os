/**
 * 状态监控 WebSocket 客户端：连接 /api/v1/ws，打开后订阅 metrics，
 * 收到 metrics 消息时回调 onSnapshot；非主动关闭时 3 秒后自动重连。
 */
import type { Snapshot } from './metrics'

/** 返回的句柄：close() 后停止重连并关闭底层连接。 */
export interface MetricsSocketHandle {
  close(): void
}

/** 重连延迟（毫秒）。 */
const RECONNECT_DELAY_MS = 3000

/**
 * 建立同源 WebSocket 连接并订阅 metrics 主题。
 * 参数 onSnapshot: 收到 type=metrics 消息时以 data 快照回调。
 * 返回句柄，组件卸载时必须调用 close() 释放连接与重连定时器。
 */
export function connectMetricsSocket(onSnapshot: (snap: Snapshot) => void): MetricsSocketHandle {
  let closed = false
  let socket: WebSocket | null = null
  let reconnectTimer: ReturnType<typeof setTimeout> | null = null

  /** 根据当前页面协议构造同源 ws(s) 地址。 */
  function socketURL(): string {
    const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
    return `${protocol}//${window.location.host}/api/v1/ws`
  }

  /** 建立一次连接并绑定事件；断线后按延迟重连。 */
  function connect(): void {
    if (closed) return
    try {
      socket = new WebSocket(socketURL())
    } catch {
      scheduleReconnect()
      return
    }
    socket.onopen = () => {
      if (closed) {
        socket?.close()
        return
      }
      socket?.send(JSON.stringify({ type: 'subscribe', topic: 'metrics' }))
    }
    socket.onmessage = (event: MessageEvent) => {
      try {
        const message = JSON.parse(String(event.data)) as { type?: string; data?: Snapshot }
        if (message.type === 'metrics' && message.data) {
          onSnapshot(message.data)
        }
      } catch {
        // 忽略无法解析的消息。
      }
    }
    socket.onclose = () => {
      if (closed) return
      scheduleReconnect()
    }
    socket.onerror = () => {
      // 浏览器随后会触发 onclose，由 onclose 统一安排重连。
    }
  }

  /** 安排一次延迟重连（去重，最多存在一个定时器）。 */
  function scheduleReconnect(): void {
    if (closed || reconnectTimer !== null) return
    reconnectTimer = setTimeout(() => {
      reconnectTimer = null
      connect()
    }, RECONNECT_DELAY_MS)
  }

  connect()

  return {
    close(): void {
      closed = true
      if (reconnectTimer !== null) {
        clearTimeout(reconnectTimer)
        reconnectTimer = null
      }
      if (socket) {
        // 先解绑事件，避免主动关闭触发 onclose 重连。
        socket.onopen = null
        socket.onmessage = null
        socket.onclose = null
        socket.onerror = null
        try {
          socket.close()
        } catch {
          // 关闭异常忽略。
        }
        socket = null
      }
    },
  }
}
