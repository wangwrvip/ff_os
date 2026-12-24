import { describe, expect, it } from 'vitest'
import manifest from '../../../internal/internalapps/apps.json'
import { BUILTIN_APPS, getApps, isInternalAppEnabled } from './registry'

describe('内置应用可见性', () => {
  it('普通用户可见系统设置入口（用于修改密码）', () => {
    const ids = getApps('user').map((app) => app.id)
    expect(ids).toContain('settings')
    expect(ids).toContain('files')
  })
})

describe('内置应用清单', () => {
  it('内置应用与 internal/internalapps/apps.json 一致：顺序、标题、图标与窗口尺寸', () => {
    expect(BUILTIN_APPS.map((app) => app.id)).toEqual(manifest.map((entry) => entry.id))
    manifest.forEach((entry, index) => {
      expect(BUILTIN_APPS[index]).toMatchObject({
        title: entry.title,
        icon: entry.icon,
        kind: 'native',
        defaultWidth: entry.width,
        defaultHeight: entry.height,
      })
    })
    // 每个内置应用都必须挂上自己的视图组件，否则窗口打开后是一片空白。
    for (const app of BUILTIN_APPS) expect(app.component).toBeTruthy()
  })

  it('未设置 FFOS_APPS 时启用全部内部应用', () => {
    for (const entry of manifest) expect(isInternalAppEnabled(entry.id)).toBe(true)
    expect(isInternalAppEnabled('not-an-app')).toBe(false)
  })
})
