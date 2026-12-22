import { describe, expect, it, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { reactive } from 'vue'
import AppsView from './AppsView.vue'
import { useAppsStore } from '../stores/apps'
import { useAuthStore } from '../stores/auth'
import type { AppView } from '../api/apps'

// mock 应用 store，验证 AppsView 的渲染与用户交互；保留真实 appIconURL。
vi.mock('../stores/apps', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../stores/apps')>()
  return {
    ...actual,
    useAppsStore: vi.fn(),
  }
})

const mockedUseAppsStore = vi.mocked(useAppsStore)

/** 构造运行中应用视图。 */
function makeApp(overrides: Partial<AppView> = {}): AppView {
  return {
    id: 'com.example.app',
    name: 'Demo App',
    version: '1.0.0',
    description: 'demo',
    icon: 'icon.svg',
    publisher: 'example',
    entry: { type: 'iframe', path: '/' },
    status: 'running',
    autostart: true,
    allowedUserIds: [],
    ...overrides,
  }
}

/** 挂载 AppsView 并注入当前角色与 fake store。 */
function mountView(role: 'admin' | 'user', apps: AppView[]) {
  const pinia = createPinia()
  setActivePinia(pinia)
  const auth = useAuthStore()
  auth.user = { id: role === 'admin' ? 1 : 2, username: role === 'admin' ? 'admin' : 'alice', role }
  const store = reactive({
    apps,
    loaded: true,
    load: vi.fn(async () => {}),
    install: vi.fn(async (_file: File) => {}),
    uninstall: vi.fn(async (_id: string, _deleteData: boolean) => {}),
    start: vi.fn(async (_id: string) => {}),
    stop: vi.fn(async (_id: string) => {}),
    restart: vi.fn(async (_id: string) => {}),
    update: vi.fn(async (_id: string, _patch: unknown) => {}),
    logs: vi.fn(async (_id: string) => ['line one', 'line two']),
    getIframeAppDef: vi.fn(),
  })
  mockedUseAppsStore.mockReturnValue(store as unknown as ReturnType<typeof useAppsStore>)
  const wrapper = mount(AppsView, { global: { plugins: [pinia] } })
  return { wrapper, store }
}

describe('AppsView', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('渲染应用列表与状态标签', async () => {
    const apps = [
      makeApp(),
      makeApp({ id: 'com.example.static', name: 'Static App', version: '2.0.0', status: 'static' }),
    ]
    const { wrapper } = mountView('admin', apps)
    await flushPromises()
    const text = wrapper.text()
    expect(text).toContain('Demo App')
    expect(text).toContain('2.0.0')
    const iconImg = wrapper.find('[data-testid="app-row-com.example.app"] img')
    expect(iconImg.exists()).toBe(true)
    expect(iconImg.attributes('src')).toBe('/api/v1/apps/com.example.app/icon')
    expect(wrapper.find('[data-testid="app-status-com.example.app"]').text()).toContain('运行中')
    expect(wrapper.find('[data-testid="app-status-com.example.static"]').text()).toContain('静态')
  })

  it('admin 上传 .opkg 触发 install', async () => {
    const { wrapper, store } = mountView('admin', [makeApp()])
    await flushPromises()
    const input = wrapper.find('[data-testid="app-install-input"]')
    expect(input.exists()).toBe(true)
    const file = new File(['pkg'], 'demo.opkg')
    Object.defineProperty(input.element, 'files', { value: [file], configurable: true })
    await input.trigger('change')
    await flushPromises()
    expect(store.install).toHaveBeenCalledWith(expect.any(File))
    const calledFile = (store.install.mock.calls[0] as unknown[])[0] as File
    expect(calledFile.name).toBe('demo.opkg')
  })

  it('点击停止调用 store.stop', async () => {
    const { wrapper, store } = mountView('admin', [makeApp()])
    await flushPromises()
    await wrapper.find('[data-testid="app-stop-com.example.app"]').trigger('click')
    await flushPromises()
    expect(store.stop).toHaveBeenCalledWith('com.example.app')
  })

  it('卸载先弹 ConfirmDialog，确认后调用 store.uninstall', async () => {
    const { wrapper, store } = mountView('admin', [makeApp()])
    await flushPromises()
    await wrapper.find('[data-testid="app-uninstall-com.example.app"]').trigger('click')
    expect(wrapper.find('[data-testid="confirm-dialog"]').exists()).toBe(true)
    await wrapper.find('[data-testid="confirm-ok"]').trigger('click')
    await flushPromises()
    expect(store.uninstall).toHaveBeenCalledWith('com.example.app', false)
  })

  it('普通用户看不到上传/启停/卸载/日志按钮', async () => {
    const { wrapper } = mountView('user', [makeApp()])
    await flushPromises()
    expect(wrapper.find('[data-testid="app-install-input"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid^="app-stop-"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid^="app-start-"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid^="app-restart-"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid^="app-uninstall-"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="app-logs-com.example.app"]').exists()).toBe(false)
  })

  it('点击日志调用 store.logs 并展示日志行', async () => {
    const { wrapper, store } = mountView('admin', [makeApp()])
    await flushPromises()
    await wrapper.find('[data-testid="app-logs-com.example.app"]').trigger('click')
    await flushPromises()
    expect(store.logs).toHaveBeenCalledWith('com.example.app')
    const content = wrapper.find('[data-testid="app-logs-content"]')
    expect(content.exists()).toBe(true)
    expect(content.text()).toContain('line one')
    expect(content.text()).toContain('line two')
  })

  it('admin 切换自启复选框调用 store.update', async () => {
    const { wrapper, store } = mountView('admin', [makeApp()])
    await flushPromises()
    const checkbox = wrapper.find('[data-testid="app-autostart-com.example.app"]')
    await checkbox.setValue(false)
    await flushPromises()
    expect(store.update).toHaveBeenCalledWith('com.example.app', { autostart: false })
  })
})
