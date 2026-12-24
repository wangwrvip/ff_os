import { describe, expect, it, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import SettingsView from './SettingsView.vue'
import * as usersApi from '../api/users'
import * as filesApi from '../api/files'
import * as settingsApi from '../api/settings'
import { useAuthStore } from '../stores/auth'

// 用一个可以原地修改的数组控制「本构建启用的内部应用」，模拟不同的裁剪结果。
// 注册表的 isInternalAppEnabled 每次调用都读取这个数组，所以每个用例可以给出不同的结果。
const trimmed = vi.hoisted(() => ({ enabled: [] as string[] }))

// 只替换启用列表；isInternalAppEnabled 与类型信息保持真实实现。
vi.mock('virtual:ffos-internal-apps', async (importOriginal) => {
  const actual = await importOriginal<typeof import('virtual:ffos-internal-apps')>()
  return { ...actual, ENABLED_INTERNAL_APP_IDS: trimmed.enabled }
})

// 隔离后端：mock 用户、文件与设置 API。
vi.mock('../api/users', () => ({
  listUsers: vi.fn(),
  createUser: vi.fn(),
  updateUser: vi.fn(),
  deleteUser: vi.fn(),
  changePassword: vi.fn(),
}))
vi.mock('../api/files', () => ({
  getMyRoots: vi.fn(),
  listFiles: vi.fn(),
  statFile: vi.fn(),
  mkdir: vi.fn(),
  renameFile: vi.fn(),
  copyFile: vi.fn(),
  moveFile: vi.fn(),
  deleteFile: vi.fn(),
  uploadFile: vi.fn(),
  searchFiles: vi.fn(),
  downloadUrl: vi.fn(),
  getFileRoots: vi.fn(),
  setUserFileRoots: vi.fn(),
  getUserFileRoots: vi.fn(),
}))
vi.mock('../api/settings', () => ({
  getSettings: vi.fn(),
  updateSettings: vi.fn(),
}))

const mockedUsers = vi.mocked(usersApi)
const mockedFiles = vi.mocked(filesApi)
const mockedSettings = vi.mocked(settingsApi)

/** 以管理员身份挂载系统设置视图。 */
function mountAdmin() {
  const pinia = createPinia()
  setActivePinia(pinia)
  const auth = useAuthStore()
  auth.user = { id: 1, username: 'admin', role: 'admin' }
  return mount(SettingsView, { global: { plugins: [pinia] } })
}

/** 页签与对应面板是否都已隐藏。 */
function expectTabHidden(wrapper: ReturnType<typeof mountAdmin>, tab: string) {
  expect(wrapper.find(`[data-testid="tab-${tab}"]`).exists(), `页签 ${tab}`).toBe(false)
  expect(wrapper.find(`[data-testid="panel-${tab}"]`).exists(), `面板 ${tab}`).toBe(false)
}

describe('SettingsView（裁剪构建）', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    trimmed.enabled.length = 0
    mockedUsers.listUsers.mockResolvedValue([
      { id: 1, username: 'admin', role: 'admin', disabled: false, createdAt: 1, updatedAt: 1 },
    ])
    mockedFiles.getFileRoots.mockResolvedValue([
      { id: 1, name: '文件空间', path: '/userdata/ff_os/files', access: 'rw' },
    ])
    mockedSettings.getSettings.mockResolvedValue({
      'resmon.sample_interval_seconds': '2',
      'resmon.retention_days': '7',
    })
  })

  it('仅启用 settings：只显示用户管理，不请求文件空间与监控设置接口', async () => {
    trimmed.enabled.push('settings')
    const wrapper = mountAdmin()
    await flushPromises()

    expect(wrapper.find('[data-testid="tab-users"]').exists()).toBe(true)
    expectTabHidden(wrapper, 'roots')
    expectTabHidden(wrapper, 'grants')
    expectTabHidden(wrapper, 'metrics')
    // 被裁应用的后端接口不存在（404），页面不应再去请求它们。
    expect(mockedFiles.getFileRoots).not.toHaveBeenCalled()
    expect(mockedSettings.getSettings).not.toHaveBeenCalled()
    expect(mockedUsers.listUsers).toHaveBeenCalledTimes(1)
  })

  it('启用 settings 与 resource-manager：显示监控设置，不显示文件页签', async () => {
    trimmed.enabled.push('settings', 'resource-manager')
    const wrapper = mountAdmin()
    await flushPromises()

    expect(wrapper.find('[data-testid="tab-metrics"]').exists()).toBe(true)
    expectTabHidden(wrapper, 'roots')
    expectTabHidden(wrapper, 'grants')
    expect(mockedSettings.getSettings).toHaveBeenCalledTimes(1)
    expect(mockedFiles.getFileRoots).not.toHaveBeenCalled()
  })

  it('启用 settings 与 files：显示文件页签，不显示监控设置', async () => {
    trimmed.enabled.push('settings', 'files')
    const wrapper = mountAdmin()
    await flushPromises()

    expect(wrapper.find('[data-testid="tab-roots"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="tab-grants"]').exists()).toBe(true)
    expectTabHidden(wrapper, 'metrics')
    expect(mockedFiles.getFileRoots).toHaveBeenCalledTimes(1)
    expect(mockedSettings.getSettings).not.toHaveBeenCalled()
  })
})
