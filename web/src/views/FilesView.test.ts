import { describe, expect, it, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import FilesView from './FilesView.vue'
import * as filesApi from '../api/files'
import { useAuthStore } from '../stores/auth'

// 隔离后端接口：对文件 API 做模块级 mock。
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
}))

const mocked = vi.mocked(filesApi)

/** 当前测试的根目录文件列表（mock 刷新时返回同一数组）。 */
let rootItems: Array<{ name: string; type: string; size: number; mtime: number }>

/** 挂载 FilesView。 */
function mountView(role = 'admin') {
  const pinia = createPinia()
  setActivePinia(pinia)
  const auth = useAuthStore()
  auth.user = { id: 1, username: role === 'admin' ? 'admin' : 'alice', role }
  return mount(FilesView, { global: { plugins: [pinia] } })
}

describe('FilesView', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    rootItems = [
      { name: 'sub', type: 'dir', size: 0, mtime: 1700000000 },
      { name: 'a.txt', type: 'file', size: 1234, mtime: 1700000000 },
    ]
    mocked.getMyRoots.mockResolvedValue([
      { id: 1, name: '文件空间', path: '/userdata/ff_os/files', access: 'rw' },
    ])
    mocked.listFiles.mockImplementation(async (_rootId: number, path: string) => {
      if (path === 'sub') {
        return {
          items: [{ name: 'inside.txt', type: 'file', size: 10, mtime: 1700000000 }],
          truncated: false,
        }
      }
      return { items: [...rootItems], truncated: false }
    })
    mocked.deleteFile.mockImplementation(async (_rootId: number, path: string) => {
      const name = path.split('/').pop() ?? path
      rootItems = rootItems.filter((item) => item.name !== name)
    })
    mocked.uploadFile.mockImplementation(async (_rootId: number, _path: string, file: File) => {
      rootItems = [...rootItems, { name: file.name, type: 'file', size: file.size, mtime: 1700000100 }]
    })
    mocked.renameFile.mockImplementation(async (_rootId: number, path: string, newName: string) => {
      const name = path.split('/').pop() ?? path
      rootItems = rootItems.map((item) => (item.name === name ? { ...item, name: newName } : item))
    })
    mocked.mkdir.mockResolvedValue(undefined)
    mocked.copyFile.mockResolvedValue(undefined)
    mocked.moveFile.mockResolvedValue(undefined)
    mocked.downloadUrl.mockImplementation(
      (rootId: number, path: string) => `/api/v1/files/download?rootId=${rootId}&path=${encodeURIComponent(path)}`,
    )
    mocked.searchFiles.mockResolvedValue({ items: [], truncated: false })
  })

  it('渲染固定文件空间选择器、目录项与格式化容量', async () => {
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.find('[data-testid="root-select"]').exists()).toBe(true)
    const text = wrapper.text()
    expect(text).toContain('文件空间')
    expect(text).toContain('sub')
    expect(text).toContain('a.txt')
    expect(text).toContain('1.2 KB')
  })

  it('点击目录进入子目录并更新面包屑，点击返回上级恢复', async () => {
    const wrapper = mountView()
    await flushPromises()
    await wrapper.find('[data-testid="open-sub"]').trigger('click')
    await flushPromises()
    expect(mocked.listFiles).toHaveBeenLastCalledWith(1, 'sub', 1)
    expect(wrapper.find('[data-testid="breadcrumb"]').text()).toContain('sub')
    expect(wrapper.text()).toContain('inside.txt')

    await wrapper.find('[data-testid="go-up"]').trigger('click')
    await flushPromises()
    expect(mocked.listFiles).toHaveBeenLastCalledWith(1, '', 1)
    expect(wrapper.find('[data-testid="breadcrumb"]').text()).not.toContain('sub')
  })

  it('删除先弹 ConfirmDialog，确认后调用 deleteFile 并刷新列表', async () => {
    const wrapper = mountView()
    await flushPromises()
    await wrapper.find('[data-testid="delete-a.txt"]').trigger('click')
    expect(wrapper.find('[data-testid="confirm-dialog"]').exists()).toBe(true)
    await wrapper.find('[data-testid="confirm-ok"]').trigger('click')
    await flushPromises()
    expect(mocked.deleteFile).toHaveBeenCalledWith(1, 'a.txt', false)
    expect(wrapper.find('[data-testid="item-a.txt"]').exists()).toBe(false)
  })

  it('上传文件调用 uploadFile 后刷新列表出现新文件', async () => {
    const wrapper = mountView()
    await flushPromises()
    const input = wrapper.find('[data-testid="upload-input"]')
    const file = new File(['hello'], 'new.txt', { type: 'text/plain' })
    Object.defineProperty(input.element, 'files', { value: [file], configurable: true })
    await input.trigger('change')
    await flushPromises()
    expect(mocked.uploadFile).toHaveBeenCalledWith(1, '', expect.any(File))
    expect(wrapper.text()).toContain('new.txt')
  })

  it('搜索调用 searchFiles 并展示结果与截断提示', async () => {
    mocked.searchFiles.mockResolvedValue({
      items: [{ name: 'match.txt', type: 'file', size: 5, mtime: 1700000000 }],
      truncated: true,
    })
    const wrapper = mountView()
    await flushPromises()
    await wrapper.find('[data-testid="search-input"]').setValue('match')
    await wrapper.find('[data-testid="search-form"]').trigger('submit')
    await flushPromises()
    expect(mocked.searchFiles).toHaveBeenCalledWith(1, '', 'match')
    const results = wrapper.find('[data-testid="search-results"]')
    expect(results.text()).toContain('match.txt')
    expect(results.text()).toContain('截断')
  })

  it('只读授权时隐藏写操作按钮，仅保留下载与浏览', async () => {
    mocked.getMyRoots.mockResolvedValue([
      { id: 1, name: '文件空间', path: '/userdata/ff_os/files', access: 'ro' },
    ])
    const wrapper = mountView()
    await flushPromises()
    expect(mocked.listFiles).toHaveBeenLastCalledWith(1, '', 1)
    expect(wrapper.text()).toContain('sub')
    expect(wrapper.find('[data-testid="new-folder"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="upload-input"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="delete-a.txt"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="rename-a.txt"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="copy-a.txt"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="move-a.txt"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="download-a.txt"]').exists()).toBe(true)
  })

  it('普通用户未获授权时显示空状态提示且不渲染文件表格', async () => {
    mocked.getMyRoots.mockResolvedValue([])
    const wrapper = mountView('user')
    await flushPromises()
    expect(wrapper.find('[data-testid="files-empty"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="files-empty"]').text()).toContain('暂无可用文件空间')
    expect(wrapper.find('[data-testid="files-table"]').exists()).toBe(false)
    expect(mocked.listFiles).not.toHaveBeenCalled()
  })

  it('重命名使用小型表单并调用 renameFile', async () => {
    const wrapper = mountView()
    await flushPromises()
    await wrapper.find('[data-testid="rename-a.txt"]').trigger('click')
    const input = wrapper.find('[data-testid="action-target-input"]')
    expect((input.element as HTMLInputElement).value).toBe('a.txt')
    await input.setValue('b.txt')
    await wrapper.find('[data-testid="action-save"]').trigger('click')
    await flushPromises()
    expect(mocked.renameFile).toHaveBeenCalledWith(1, 'a.txt', 'b.txt')
  })

  it('新建文件夹调用 mkdir 并刷新列表', async () => {
    mocked.mkdir.mockImplementation(async (_rootId: number, path: string) => {
      rootItems = [...rootItems, { name: path, type: 'dir', size: 0, mtime: 1700000100 }]
    })
    const wrapper = mountView()
    await flushPromises()
    await wrapper.find('[data-testid="new-folder"]').trigger('click')
    const input = wrapper.find('[data-testid="new-folder-input"]')
    await input.setValue('created')
    await wrapper.find('[data-testid="new-folder-save"]').trigger('click')
    await flushPromises()
    expect(mocked.mkdir).toHaveBeenCalledWith(1, 'created')
    expect(wrapper.text()).toContain('created')
  })
})
