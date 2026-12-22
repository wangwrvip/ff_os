import { describe, it, expect, beforeEach, vi } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'
import { handleAppMessage, VERSION } from './protocol'
import { useWindowStore } from './windowStore'
import type { AppDef } from '../apps/registry'

// 测试应用：原生窗口足够验证协议到窗口管理器的转发。
const app: AppDef = { id: 'files', title: '文件管理', icon: 'files', kind: 'native' }

// 构造最小 MessageEvent 替身（只包含协议读取的字段）。
function msgEvent(source: unknown, data: unknown): MessageEvent {
  return { source, data } as unknown as MessageEvent
}

describe('Host Bridge protocol', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  it('来源匹配且版本正确时 setTitle 调用 wm.setTitle 并返回 true', () => {
    const wm = useWindowStore()
    const id = wm.open(app)
    const sw = {} as Window
    const spy = vi.spyOn(wm, 'setTitle')
    const ok = handleAppMessage(
      sw,
      msgEvent(sw, { v: VERSION, type: 'osdir:window.setTitle', title: '应用标题' }),
      wm,
      vi.fn(),
    )
    expect(ok).toBe(true)
    expect(spy).toHaveBeenCalledWith(id, '应用标题')
  })

  it('osdir:notify 调用 notify 收到文本', () => {
    const wm = useWindowStore()
    wm.open(app)
    const sw = {} as Window
    const notify = vi.fn()
    const ok = handleAppMessage(sw, msgEvent(sw, { v: 1, type: 'osdir:notify', text: '任务完成' }), wm, notify)
    expect(ok).toBe(true)
    expect(notify).toHaveBeenCalledWith('任务完成')
  })

  it('osdir:resize 更新窗口尺寸并限制最小 320x200', () => {
    const wm = useWindowStore()
    const id = wm.open(app)
    const sw = {} as Window
    handleAppMessage(sw, msgEvent(sw, { v: 1, type: 'osdir:resize', width: 100, height: 100 }), wm, vi.fn())
    expect(wm.windows[0].width).toBe(320)
    expect(wm.windows[0].height).toBe(200)
    handleAppMessage(sw, msgEvent(sw, { v: 1, type: 'osdir:resize', width: 640, height: 480 }), wm, vi.fn())
    expect(wm.windows[0].width).toBe(640)
    expect(wm.windows[0].height).toBe(480)
    expect(id).toBeTruthy()
  })

  it('来源不匹配返回 false 且无副作用', () => {
    const wm = useWindowStore()
    wm.open(app)
    const sw = {} as Window
    const other = {} as Window
    const spy = vi.spyOn(wm, 'setTitle')
    const notify = vi.fn()
    const ok = handleAppMessage(
      sw,
      msgEvent(other, { v: 1, type: 'osdir:notify', text: 'x' }),
      wm,
      notify,
    )
    expect(ok).toBe(false)
    expect(notify).not.toHaveBeenCalled()
    expect(spy).not.toHaveBeenCalled()
  })

  it('版本错误、sourceWindow 为空、未知类型返回 false 且无副作用', () => {
    const wm = useWindowStore()
    wm.open(app)
    const sw = {} as Window
    const notify = vi.fn()
    expect(handleAppMessage(sw, msgEvent(sw, { v: 2, type: 'osdir:notify', text: 'x' }), wm, notify)).toBe(false)
    expect(handleAppMessage(null, msgEvent(sw, { v: 1, type: 'osdir:notify', text: 'x' }), wm, notify)).toBe(false)
    expect(handleAppMessage(sw, msgEvent(sw, { v: 1, type: 'osdir:unknown' }), wm, notify)).toBe(false)
    expect(handleAppMessage(sw, msgEvent(sw, null), wm, notify)).toBe(false)
    expect(notify).not.toHaveBeenCalled()
  })
})
