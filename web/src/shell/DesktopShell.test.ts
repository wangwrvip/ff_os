import { describe, it, expect, beforeEach, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createRouter, createMemoryHistory } from 'vue-router'
import DesktopShell from './DesktopShell.vue'
import { useWindowStore } from '../wm/windowStore'
import { useAuthStore } from '../stores/auth'
import * as appsApi from '../api/apps'
import manifest from '../../../internal/internalapps/apps.json'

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
  // 挂载到 document.body，使 iframe 接入文档并可取得 contentWindow。
  const wrapper = mount(DesktopShell, { attachTo: document.body, global: { plugins: [pinia, router] } })
  return { wrapper, wm: useWindowStore() }
}

describe('DesktopShell', () => {
  beforeEach(() => {
    document.body.innerHTML = ''
    vi.clearAllMocks()
    mockedListApps.mockResolvedValue([])
  })

  // 图标数取自清单：新增内置应用时不需要改这里。
  it(`渲染 ${manifest.length} 个内置桌面图标`, async () => {
    const { wrapper } = mountShell()
    await flushPromises()
    expect(wrapper.findAll('[data-testid^="app-icon-"]')).toHaveLength(manifest.length)
    expect(wrapper.find('[data-testid="app-icon-files"]').exists()).toBe(true)
  })

  it('点击「文件管理」打开窗口', async () => {
    const { wrapper, wm } = mountShell()
    await flushPromises()
    await wrapper.find('[data-testid="app-icon-files"]').trigger('click')
    expect(wm.windows).toHaveLength(1)
    expect(wrapper.find('[data-testid="window-files"]').exists()).toBe(true)
  })

  it('最小化后窗口元素仍在 DOM（v-show）', async () => {
    const { wrapper, wm } = mountShell()
    await flushPromises()
    await wrapper.find('[data-testid="app-icon-files"]').trigger('click')
    const win = wm.windows[0]
    wm.minimize(win.id)
    await wrapper.vm.$nextTick()
    const el = wrapper.find('[data-testid="window-files"]')
    expect(el.exists()).toBe(true)
    expect((el.element as HTMLElement).style.display).toBe('none')
  })

  it('已安装 iframe 应用出现在开始菜单，点击打开窗口并支持 Host Bridge 改标题', async () => {
    mockedListApps.mockResolvedValue([
      {
        id: 'com.example.hello',
        name: 'Hello App',
        version: '1.0.0',
        description: '',
        icon: 'icon.svg',
        publisher: '',
        entry: { type: 'iframe', path: '/' },
        status: 'static',
        autostart: true,
        allowedUserIds: [],
      },
    ])
    const { wrapper, wm } = mountShell()
    await flushPromises()
    // 桌面图标使用图标接口提供的图片，而不是显示 icon.svg 文本。
    const desktopIcon = wrapper.find('[data-testid="app-icon-app:com.example.hello"]')
    expect(desktopIcon.exists()).toBe(true)
    expect(desktopIcon.text()).not.toContain('icon.svg')
    expect(desktopIcon.find('img').attributes('src')).toBe('/api/v1/apps/com.example.hello/icon')
    // 内置应用仍显示字符图标。
    expect(wrapper.find('[data-testid="app-icon-files"] img').exists()).toBe(false)
    await wrapper.find('[data-testid="start-button"]').trigger('click')
    const startApp = wrapper.findAll('[data-testid^="start-app-"]').find((b) => b.text().includes('Hello App'))
    expect(startApp).toBeTruthy()
    expect(startApp!.find('img').attributes('src')).toBe('/api/v1/apps/com.example.hello/icon')
    await startApp!.trigger('click')
    await flushPromises()

    expect(wm.windows).toHaveLength(1)
    expect(wm.windows[0].kind).toBe('iframe')
    expect(wrapper.find('[data-testid="window-app:com.example.hello"] .wm-icon img').attributes('src')).toBe(
      '/api/v1/apps/com.example.hello/icon',
    )
    expect(wrapper.find('[data-testid="taskbar-item-app:com.example.hello"] .task-icon img').attributes('src')).toBe(
      '/api/v1/apps/com.example.hello/icon',
    )
    const iframe = wrapper.find('[data-testid="app-iframe-com.example.hello"]')
    expect(iframe.exists()).toBe(true)
    expect(iframe.attributes('src')).toBe('/apps/com.example.hello/')

    // 模拟 iframe 应用通过 Host Bridge 修改窗口标题（appId 为 manifest id）。
    const cw = (iframe.element as HTMLIFrameElement).contentWindow
    expect(cw).toBeTruthy()
    window.dispatchEvent(
      new MessageEvent('message', {
        source: cw,
        data: {
          v: 1,
          type: 'ffos:window.setTitle',
          appId: 'com.example.hello',
          title: '新标题',
        },
      }),
    )
    await flushPromises()
    expect(wrapper.find('[data-testid="window-title"]').text()).toBe('新标题')
  })

  it('entry.type 为 url 的已安装应用在开始菜单点击时新标签打开而不创建窗口', async () => {
    mockedListApps.mockResolvedValue([
      {
        id: 'com.example.url',
        name: 'URL App',
        version: '1.0.0',
        description: '',
        icon: 'icon.svg',
        publisher: '',
        entry: { type: 'url', path: '/' },
        status: 'static',
        autostart: true,
        allowedUserIds: [],
      },
    ])
    const openSpy = vi.spyOn(window, 'open').mockImplementation(() => null)
    const { wrapper, wm } = mountShell()
    await flushPromises()
    await wrapper.find('[data-testid="start-button"]').trigger('click')
    const item = wrapper.findAll('[data-testid^="start-app-"]').find((b) => b.text().includes('URL App'))
    expect(item).toBeTruthy()
    await item!.trigger('click')
    await flushPromises()
    expect(openSpy).toHaveBeenCalledWith('/apps/com.example.url/', '_blank', 'noopener,noreferrer')
    expect(wm.windows).toHaveLength(0)
    openSpy.mockRestore()
  })
})
