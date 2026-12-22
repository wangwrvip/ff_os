import { describe, expect, it } from 'vitest'
import { getApps } from './registry'

describe('内置应用可见性', () => {
  it('普通用户可见系统设置入口（用于修改密码）', () => {
    const ids = getApps('user').map((app) => app.id)
    expect(ids).toContain('settings')
    expect(ids).toContain('files')
  })
})
