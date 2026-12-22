import { describe, expect, it, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import SettingsView from './SettingsView.vue'
import * as usersApi from '../api/users'
import * as filesApi from '../api/files'
import * as settingsApi from '../api/settings'
import { useAuthStore } from '../stores/auth'

// 隔离后端：mock 用户与文件根 API。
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
  createFileRoot: vi.fn(),
  updateFileRoot: vi.fn(),
  deleteFileRoot: vi.fn(),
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

/** 挂载 SettingsView 并设置当前用户。 */
function mountView(role: 'admin' | 'user', id = role === 'admin' ? 1 : 2) {
  const pinia = createPinia()
  setActivePinia(pinia)
  const auth = useAuthStore()
  auth.user = { id, username: role === 'admin' ? 'admin' : 'alice', role }
  return mount(SettingsView, { global: { plugins: [pinia] } })
}

describe('SettingsView', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockedUsers.listUsers.mockResolvedValue([
      { id: 1, username: 'admin', role: 'admin', disabled: false, createdAt: 1, updatedAt: 1 },
      { id: 2, username: 'alice', role: 'user', disabled: false, createdAt: 1, updatedAt: 1 },
    ])
    mockedUsers.createUser.mockResolvedValue({
      id: 3,
      username: 'bob',
      role: 'user',
      disabled: false,
      createdAt: 1,
      updatedAt: 1,
    })
    mockedUsers.updateUser.mockResolvedValue({
      id: 2,
      username: 'alice',
      role: 'user',
      disabled: true,
      createdAt: 1,
      updatedAt: 2,
    })
    mockedUsers.deleteUser.mockResolvedValue(undefined)
    mockedUsers.changePassword.mockResolvedValue(undefined)
    mockedFiles.getFileRoots.mockResolvedValue([
      { id: 1, name: 'docs', path: '/srv/docs', access: 'rw' },
    ])
    mockedFiles.createFileRoot.mockResolvedValue({ id: 2, name: 'media', path: '/srv/media', access: 'rw' })
    mockedFiles.updateFileRoot.mockResolvedValue({ id: 1, name: 'docs', path: '/srv/docs', access: 'rw' })
    mockedFiles.deleteFileRoot.mockResolvedValue(undefined)
    mockedFiles.setUserFileRoots.mockResolvedValue(undefined)
    mockedFiles.getUserFileRoots.mockResolvedValue([])
    mockedSettings.getSettings.mockResolvedValue({
      'metrics.sample_interval_seconds': '2',
      'metrics.retention_days': '7',
    })
    mockedSettings.updateSettings.mockResolvedValue({
      'metrics.sample_interval_seconds': '3',
      'metrics.retention_days': '14',
    })
  })

  it('admin 显示「用户管理」「文件根」页签与修改密码之外的设置内容', async () => {
    const wrapper = mountView('admin')
    await flushPromises()
    expect(wrapper.find('[data-testid="tab-users"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="tab-roots"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="tab-users"]').text()).toContain('用户管理')
    expect(wrapper.find('[data-testid="tab-roots"]').text()).toContain('文件根')
    expect(wrapper.find('[data-testid="change-password-form"]').exists()).toBe(false)
  })

  it('创建用户表单提交调用 createUser 并刷新列表', async () => {
    const wrapper = mountView('admin')
    await flushPromises()
    const form = wrapper.find('[data-testid="create-user-form"]')
    await form.find('[data-testid="new-username"]').setValue('bob')
    await form.find('[data-testid="new-password"]').setValue('password123')
    await form.find('[data-testid="new-role"]').setValue('user')
    await form.trigger('submit')
    await flushPromises()
    expect(mockedUsers.createUser).toHaveBeenCalledWith({
      username: 'bob',
      password: 'password123',
      role: 'user',
    })
    expect(mockedUsers.listUsers).toHaveBeenCalledTimes(2)
  })

  it('用户行禁用开关调用 updateUser(userId,{disabled:true})', async () => {
    const wrapper = mountView('admin')
    await flushPromises()
    await wrapper.find('[data-testid="toggle-disabled-2"]').trigger('click')
    await flushPromises()
    expect(mockedUsers.updateUser).toHaveBeenCalledWith(2, { disabled: true })
  })

  it('重置密码弹窗调用 changePassword', async () => {
    const wrapper = mountView('admin')
    await flushPromises()
    await wrapper.find('[data-testid="reset-password-2"]').trigger('click')
    expect(wrapper.find('[data-testid="password-dialog"]').exists()).toBe(true)
    await wrapper.find('[data-testid="new-password-input"]').setValue('newpass123')
    await wrapper.find('[data-testid="password-submit"]').trigger('click')
    await flushPromises()
    expect(mockedUsers.changePassword).toHaveBeenCalledWith(2, { newPassword: 'newpass123' })
  })

  it('文件根页签新增根调用 createFileRoot，删除根先确认', async () => {
    const wrapper = mountView('admin')
    await flushPromises()
    await wrapper.find('[data-testid="tab-roots"]').trigger('click')
    const form = wrapper.find('[data-testid="create-root-form"]')
    await form.find('[data-testid="root-name-input"]').setValue('media')
    await form.find('[data-testid="root-path-input"]').setValue('/srv/media')
    await form.trigger('submit')
    await flushPromises()
    expect(mockedFiles.createFileRoot).toHaveBeenCalledWith('media', '/srv/media')

    await wrapper.find('[data-testid="delete-root-1"]').trigger('click')
    expect(wrapper.find('[data-testid="confirm-dialog"]').exists()).toBe(true)
    await wrapper.find('[data-testid="confirm-ok"]').trigger('click')
    await flushPromises()
    expect(mockedFiles.deleteFileRoot).toHaveBeenCalledWith(1)
  })

  it('用户授权页签勾选根与权限并保存调用 setUserFileRoots', async () => {
    const wrapper = mountView('admin')
    await flushPromises()
    await wrapper.find('[data-testid="tab-grants"]').trigger('click')
    await wrapper.find('[data-testid="grant-user-select"]').setValue('2')
    await wrapper.find('[data-testid="grant-root-1"]').setValue(true)
    await wrapper.find('[data-testid="grant-access-1"]').setValue('ro')
    await wrapper.find('[data-testid="grant-save"]').trigger('click')
    await flushPromises()
    expect(mockedFiles.setUserFileRoots).toHaveBeenCalledWith(2, [{ rootId: 1, access: 'ro' }])
  })

  it('监控设置页签加载并保存采样间隔与保留天数', async () => {
    const wrapper = mountView('admin')
    await flushPromises()
    await wrapper.find('[data-testid="tab-metrics"]').trigger('click')
    expect((wrapper.find('[data-testid="settings-interval"]').element as HTMLInputElement).value).toBe('2')
    expect((wrapper.find('[data-testid="settings-retention"]').element as HTMLInputElement).value).toBe('7')
    await wrapper.find('[data-testid="settings-interval"]').setValue('3')
    await wrapper.find('[data-testid="settings-retention"]').setValue('14')
    await wrapper.find('[data-testid="settings-save"]').trigger('click')
    await flushPromises()
    expect(mockedSettings.updateSettings).toHaveBeenCalledWith({
      'metrics.sample_interval_seconds': '3',
      'metrics.retention_days': '14',
    })
  })

  it('切换授权用户时加载其现有授权并在切换时重置', async () => {
    mockedFiles.getUserFileRoots
      .mockResolvedValueOnce([{ rootId: 1, access: 'ro' }])
      .mockResolvedValueOnce([])
    const wrapper = mountView('admin')
    await flushPromises()
    await wrapper.find('[data-testid="tab-grants"]').trigger('click')
    await wrapper.find('[data-testid="grant-user-select"]').setValue('2')
    await flushPromises()
    expect(mockedFiles.getUserFileRoots).toHaveBeenCalledWith(2)
    const checkbox = wrapper.find('[data-testid="grant-root-1"]').element as HTMLInputElement
    expect(checkbox.checked).toBe(true)
    const access = wrapper.find('[data-testid="grant-access-1"]').element as HTMLSelectElement
    expect(access.value).toBe('ro')

    await wrapper.find('[data-testid="grant-user-select"]').setValue('1')
    await flushPromises()
    expect(mockedFiles.getUserFileRoots).toHaveBeenCalledWith(1)
    expect((wrapper.find('[data-testid="grant-root-1"]').element as HTMLInputElement).checked).toBe(false)
  })

  it('普通用户不显示管理页签，仅显示修改密码并校验当前密码', async () => {
    const wrapper = mountView('user', 2)
    await flushPromises()
    expect(wrapper.find('[data-testid="tab-users"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="tab-roots"]').exists()).toBe(false)
    const form = wrapper.find('[data-testid="change-password-form"]')
    expect(form.exists()).toBe(true)
    // 未填写当前密码时阻止提交并提示。
    await form.find('[data-testid="current-password"]').setValue('')
    await form.find('[data-testid="change-new-password"]').setValue('newpass123')
    await form.trigger('submit')
    await flushPromises()
    expect(mockedUsers.changePassword).not.toHaveBeenCalled()
    expect(wrapper.find('[data-testid="password-error"]').text()).toContain('当前密码')

    await form.find('[data-testid="current-password"]').setValue('oldpass123')
    await form.find('[data-testid="change-new-password"]').setValue('newpass123')
    await form.trigger('submit')
    await flushPromises()
    expect(mockedUsers.changePassword).toHaveBeenCalledWith(2, {
      currentPassword: 'oldpass123',
      newPassword: 'newpass123',
    })
  })
})
