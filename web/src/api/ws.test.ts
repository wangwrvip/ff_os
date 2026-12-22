import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest'
import { connectMetricsSocket } from './ws'
import type { Snapshot } from './metrics'

// 可控的 WebSocket 替身：记录实例与发送内容，允许手动触发事件。
class FakeWebSocket {
  static instances: FakeWebSocket[] = []
  url: string
  sent: string[] = []
  closed = false
  onopen: (() => void) | null = null
  onmessage: ((event: { data: string }) => void) | null = null
  onclose: (() => void) | null = null
  onerror: (() => void) | null = null

  constructor(url: string) {
    this.url = url
    FakeWebSocket.instances.push(this)
  }

  send(data: string): void {
    this.sent.push(data)
  }

  close(): void {
    this.closed = true
  }
}

describe('connectMetricsSocket', () => {
  beforeEach(() => {
    FakeWebSocket.instances = []
    vi.useFakeTimers()
    vi.stubGlobal('WebSocket', FakeWebSocket)
  })
  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
  })

  it('打开后发送 subscribe 并转发 metrics 消息', () => {
    const onSnapshot = vi.fn()
    const handle = connectMetricsSocket(onSnapshot)
    expect(FakeWebSocket.instances).toHaveLength(1)
    const ws = FakeWebSocket.instances[0]
    expect(ws.url).toMatch(/^ws(s)?:\/\/.+\/api\/v1\/ws$/)
    ws.onopen?.()
    expect(JSON.parse(ws.sent[0])).toEqual({ type: 'subscribe', topic: 'metrics' })

    const snap = { ts: 1, cpuUsage: 12.5 } as Snapshot
    ws.onmessage?.({ data: JSON.stringify({ type: 'metrics', data: snap }) })
    expect(onSnapshot).toHaveBeenCalledWith(snap)
    // 忽略非法/无关消息。
    ws.onmessage?.({ data: 'not-json' })
    ws.onmessage?.({ data: JSON.stringify({ type: 'other', data: snap }) })
    expect(onSnapshot).toHaveBeenCalledTimes(1)
    handle.close()
  })

  it('断线 3 秒后重连，close 后不再重连', () => {
    const handle = connectMetricsSocket(vi.fn())
    const first = FakeWebSocket.instances[0]
    first.onclose?.()
    expect(FakeWebSocket.instances).toHaveLength(1)
    vi.advanceTimersByTime(2999)
    expect(FakeWebSocket.instances).toHaveLength(1)
    vi.advanceTimersByTime(1)
    expect(FakeWebSocket.instances).toHaveLength(2)

    handle.close()
    expect(FakeWebSocket.instances[1].closed).toBe(true)
    FakeWebSocket.instances[1].onclose?.()
    vi.advanceTimersByTime(5000)
    expect(FakeWebSocket.instances).toHaveLength(2)
  })
})
