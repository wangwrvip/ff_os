import { describe, it, expect, beforeEach } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'
import { useWindowStore } from './windowStore'
import type { AppDef } from '../apps/registry'

// 最小应用定义：用于验证窗口管理器的通用行为。
const appA: AppDef = {
  id: 'files',
  title: '文件管理',
  icon: 'files',
  kind: 'native',
  defaultWidth: 900,
  defaultHeight: 600,
}
const appB: AppDef = { id: 'resource-manager', title: '资源管理器', icon: 'resource-manager', kind: 'native' }

describe('windowStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  it('open 创建窗口、使用默认尺寸并聚焦', () => {
    const wm = useWindowStore()
    const id = wm.open(appA)
    expect(wm.windows).toHaveLength(1)
    expect(wm.activeId).toBe(id)
    const win = wm.windows[0]
    expect(win.appId).toBe('files')
    expect(win.title).toBe('文件管理')
    expect(win.width).toBe(900)
    expect(win.height).toBe(600)
    expect(win.minimized).toBe(false)
    expect(win.maximized).toBe(false)
    expect(win.x).toBeGreaterThanOrEqual(0)
    expect(win.y).toBeGreaterThanOrEqual(0)
  })

  it('重复 open 同一 appId 不新增窗口且提升 zIndex', () => {
    const wm = useWindowStore()
    const first = wm.open(appA)
    const z1 = wm.windows[0].zIndex
    const second = wm.open(appA)
    expect(second).toBe(first)
    expect(wm.windows).toHaveLength(1)
    expect(wm.windows[0].zIndex).toBeGreaterThan(z1)
    expect(wm.activeId).toBe(first)
  })

  it('minimize 后 minimized 为 true，focus 后恢复且不最小化', () => {
    const wm = useWindowStore()
    const id = wm.open(appA)
    wm.minimize(id)
    expect(wm.windows[0].minimized).toBe(true)
    wm.focus(id)
    expect(wm.windows[0].minimized).toBe(false)
    expect(wm.activeId).toBe(id)
  })

  it('toggleMaximize 切换 maximized', () => {
    const wm = useWindowStore()
    const id = wm.open(appA)
    wm.toggleMaximize(id)
    expect(wm.windows[0].maximized).toBe(true)
    wm.toggleMaximize(id)
    expect(wm.windows[0].maximized).toBe(false)
  })

  it('move/resize 更新坐标尺寸且最小 320x200', () => {
    const wm = useWindowStore()
    const id = wm.open(appA)
    wm.move(id, 100, 120)
    expect(wm.windows[0].x).toBe(100)
    expect(wm.windows[0].y).toBe(120)
    wm.resize(id, 50, 60)
    expect(wm.windows[0].width).toBe(320)
    expect(wm.windows[0].height).toBe(200)
    wm.resize(id, 800, 500)
    expect(wm.windows[0].width).toBe(800)
    expect(wm.windows[0].height).toBe(500)
  })

  it('close 移除窗口并更新 activeId', () => {
    const wm = useWindowStore()
    const a = wm.open(appA)
    const b = wm.open(appB)
    wm.close(b)
    expect(wm.windows.map((w) => w.id)).toEqual([a])
    expect(wm.activeId).toBe(a)
    wm.close(a)
    expect(wm.windows).toHaveLength(0)
    expect(wm.activeId).toBe('')
  })

  it('setTitle 与 restore 生效', () => {
    const wm = useWindowStore()
    const id = wm.open(appA)
    wm.setTitle(id, '新标题')
    expect(wm.windows[0].title).toBe('新标题')
    wm.minimize(id)
    wm.restore(id)
    expect(wm.windows[0].minimized).toBe(false)
    expect(wm.activeId).toBe(id)
  })
})
