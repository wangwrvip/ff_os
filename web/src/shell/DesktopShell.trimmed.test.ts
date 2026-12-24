import { describe, it, expect, beforeEach, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createRouter, createMemoryHistory } from 'vue-router'
import DesktopShell from './DesktopShell.vue'
import { useAuthStore } from '../stores/auth'
import * as appsApi from '../api/apps'

// 模拟只编入「文件管理」与「系统设置」的构建：应用中心不在其中。
vi.mock('virtual:ffos-internal-apps', async (importOriginal) => {
  const actual = await importOriginal<typeof import('virtual:ffos-internal-apps')>()
  const enabled = ['files', 'settings']
  return {
    ...actual,
    BUILTIN_APPS: actual.BUILTIN_APPS.filter((app) => enabled.includes(app.id)),
    ENABLED_INTERNAL_APP_IDS: enabled,
  }
})

// 隔离应用列表接口，避免桌面壳测试访问真实网络。
vi.mock('../api/apps', () => ({
  listApps: vi.fn(),
  installApp: vi.fn(),
  uninstallApp: vi.fn(),
  startApp: vi.fn(),
  stopApp: vi.fn(),
  restartApp: vi.fn(),
  updateApp: vi.fn(),
  getAppLogs: vi.fn(),
}))

const mockedListApps = vi.mocked(appsApi.listApps)

/** 创建带内存路由与 Pinia 的桌面壳挂载环境。 */
function mountShell() {
  const pinia = createPinia()
  setActivePinia(pinia)
  const auth = useAuthStore()
  auth.user = { id: 1, username: 'admin', role: 'admin' }
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/', component: { template: '<div />' } }],
  })
  return mount(DesktopShell, { attachTo: document.body, global: { plugins: [pinia, router] } })
}

describe('DesktopShell（裁剪构建）', () => {
  beforeEach(() => {
    document.body.innerHTML = ''
    vi.clearAllMocks()
    mockedListApps.mockResolvedValue([])
  })

  it('应用中心未编入本构建：桌面只显示启用的内置应用，且不请求应用列表', async () => {
    const wrapper = mountShell()
    await flushPromises()

    const icons = wrapper.findAll('[data-testid^="app-icon-"]').map((el) => el.attributes('data-testid'))
    expect(icons).toEqual(['app-icon-files', 'app-icon-settings'])
    // 应用中心被裁后 /api/v1/apps 不存在（404），桌面不应再去请求它。
    expect(mockedListApps).not.toHaveBeenCalled()
  })
})
