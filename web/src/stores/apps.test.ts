import { describe, expect, it, vi, beforeEach } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useAppsStore, getIframeAppDef } from './apps'
import * as appsApi from '../api/apps'
import type { AppView } from '../api/apps'

// 隔离应用 API。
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

const mockedApi = vi.mocked(appsApi)

/** 构造应用视图测试数据。 */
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

describe('apps store', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  it('load 写入 apps 并标记 loaded', async () => {
    const app = makeApp()
    mockedApi.listApps.mockResolvedValue([app])
    const store = useAppsStore()
    expect(store.loaded).toBe(false)
    await store.load()
    expect(store.apps).toEqual([app])
    expect(store.loaded).toBe(true)
  })

  it('install 调用 installApp 后刷新列表', async () => {
    const app = makeApp({ id: 'com.example.new' })
    mockedApi.installApp.mockResolvedValue(app)
    mockedApi.listApps.mockResolvedValue([app])
    const store = useAppsStore()
    const file = new File(['pkg'], 'new.opkg')
    await store.install(file)
    expect(mockedApi.installApp).toHaveBeenCalledWith(file)
    expect(mockedApi.listApps).toHaveBeenCalledTimes(1)
    expect(store.apps.map((a) => a.id)).toEqual(['com.example.new'])
  })

  it('uninstall 调用 delete 接口并刷新列表', async () => {
    mockedApi.uninstallApp.mockResolvedValue(undefined)
    mockedApi.listApps.mockResolvedValue([])
    const store = useAppsStore()
    await store.uninstall('com.example.app', true)
    expect(mockedApi.uninstallApp).toHaveBeenCalledWith('com.example.app', true)
    expect(mockedApi.listApps).toHaveBeenCalledTimes(1)
    expect(store.apps).toEqual([])
  })

  it('start/stop/restart/update/logs 转发到对应 API', async () => {
    mockedApi.startApp.mockResolvedValue(undefined)
    mockedApi.stopApp.mockResolvedValue(undefined)
    mockedApi.restartApp.mockResolvedValue(undefined)
    mockedApi.updateApp.mockResolvedValue(makeApp({ autostart: false }))
    mockedApi.getAppLogs.mockResolvedValue(['a', 'b'])
    mockedApi.listApps.mockResolvedValue([])
    const store = useAppsStore()
    await store.start('id1')
    await store.stop('id1')
    await store.restart('id1')
    await store.update('id1', { autostart: false })
    const lines = await store.logs('id1', 50)
    expect(mockedApi.startApp).toHaveBeenCalledWith('id1')
    expect(mockedApi.stopApp).toHaveBeenCalledWith('id1')
    expect(mockedApi.restartApp).toHaveBeenCalledWith('id1')
    expect(mockedApi.updateApp).toHaveBeenCalledWith('id1', { autostart: false })
    expect(mockedApi.getAppLogs).toHaveBeenCalledWith('id1', 50)
    expect(lines).toEqual(['a', 'b'])
  })

  it('getIframeAppDef 生成正确 URL（entry.path 为 / 与 /ui）', () => {
    const rootApp = getIframeAppDef(makeApp({ id: 'com.example.root', entry: { type: 'iframe', path: '/' } }))
    expect(rootApp.id).toBe('app:com.example.root')
    expect(rootApp.kind).toBe('iframe')
    expect(rootApp.title).toBe('Demo App')
    expect(rootApp.icon).toBe('icon.svg')
    expect(rootApp.iconUrl).toBe('/api/v1/apps/com.example.root/icon')
    expect(rootApp.url).toBe('/apps/com.example.root/')

    const subApp = getIframeAppDef(makeApp({ id: 'com.example.sub', entry: { type: 'iframe', path: '/ui' } }))
    expect(subApp.url).toBe('/apps/com.example.sub/ui')
  })

  it('entry.type 为 url 时生成新标签打开类型', () => {
    const urlApp = getIframeAppDef(makeApp({ id: 'com.example.url', entry: { type: 'url', path: '/' } }))
    expect(urlApp.kind).toBe('url')
    expect(urlApp.url).toBe('/apps/com.example.url/')
  })
})
