import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import DeviceView from './DeviceView.vue'
import * as deviceApi from '../api/device'
import { useAuthStore } from '../stores/auth'

// 隔离后端：用模块级 mock 验证 DeviceView 的渲染与交互行为。
vi.mock('../api/device', () => ({
  getDeviceInfo: vi.fn(),
  getStorage: vi.fn(),
  mountStorage: vi.fn(),
  unmountStorage: vi.fn(),
  getNetwork: vi.fn(),
  updateNetwork: vi.fn(),
  getSensors: vi.fn(),
  getPeripherals: vi.fn(),
}))

const mocked = vi.mocked(deviceApi)

// 挂载 DeviceView 并设置指定角色。
function mountView(role: 'admin' | 'user') {
  const pinia = createPinia()
  setActivePinia(pinia)
  const auth = useAuthStore()
  auth.user = { id: 1, username: role === 'admin' ? 'admin' : 'alice', role }
  const wrapper = mount(DeviceView, { global: { plugins: [pinia] } })
  return { wrapper, pinia }
}

describe('DeviceView', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mocked.getDeviceInfo.mockResolvedValue({
      hostname: 'nas',
      osName: 'Ubuntu',
      osVersion: '24.04',
      kernel: '6.8.0-test',
      arch: 'x86_64',
      cpuModel: 'Test CPU',
      serial: 'SN1',
      cpuCores: 4,
      memTotal: 4 * 1024 * 1024 * 1024,
      uptimeSec: 90061,
    })
    mocked.getStorage.mockResolvedValue([
      {
        name: 'sda1',
        kname: 'sda1',
        path: '/dev/sda1',
        type: 'part',
        fstype: 'ext4',
        mountpoint: '/mnt/usb',
        model: 'Disk',
        serial: 'D1',
        size: 10 * 1024 * 1024 * 1024,
        usagePercent: 42,
      },
      {
        name: 'sda2',
        kname: 'sda2',
        path: '/dev/sda2',
        type: 'part',
        fstype: 'ntfs',
        mountpoint: '',
        model: 'Disk',
        serial: 'D1',
        size: 500 * 1024 * 1024,
        usagePercent: 0,
      },
    ])
    mocked.getNetwork.mockResolvedValue({
      interfaces: [{ name: 'eth0', mac: 'aa:bb:cc', up: true, ipv4: ['203.0.113.50'], ipv6: [] }],
      gateway: '203.0.113.1',
      dns: ['203.0.113.53'],
    })
    mocked.getSensors.mockResolvedValue([
      { name: 'cpu', kind: 'temperature', unit: 'celsius', value: 45.2 },
    ])
    mocked.getPeripherals.mockResolvedValue({
      usb: [
        {
          bus: '1',
          address: '2',
          vendorId: '1d6b',
          productId: '0002',
          product: 'Hub',
          manufacturer: 'Acme',
        },
      ],
      serial: [{ name: 'ttyUSB0', path: '/dev/ttyUSB0' }],
    })
    mocked.mountStorage.mockResolvedValue(undefined)
    mocked.unmountStorage.mockResolvedValue(undefined)
    mocked.updateNetwork.mockResolvedValue(undefined)
  })

  it('渲染系统信息卡片与存储设备行（容量格式化）', async () => {
    const { wrapper } = mountView('admin')
    await flushPromises()
    const text = wrapper.text()
    expect(text).toContain('nas')
    expect(text).toContain('6.8.0-test')
    expect(text).toContain('Test CPU')

    await wrapper.find('[data-testid="tab-storage"]').trigger('click')
    const storageText = wrapper.text()
    expect(storageText).toContain('sda1')
    expect(storageText).toContain('10.0 GB')
    expect(storageText).toContain('/mnt/usb')
  })

  it('admin 点击卸载弹出 ConfirmDialog，确认后调用 unmountStorage', async () => {
    const { wrapper } = mountView('admin')
    await flushPromises()
    await wrapper.find('[data-testid="tab-storage"]').trigger('click')
    await wrapper.find('[data-testid="unmount-sda1"]').trigger('click')
    expect(wrapper.find('[data-testid="confirm-dialog"]').exists()).toBe(true)
    await wrapper.find('[data-testid="confirm-ok"]').trigger('click')
    await flushPromises()
    expect(mocked.unmountStorage).toHaveBeenCalledWith('/mnt/usb')
  })

  it('admin 点击挂载使用默认挂载点并调用 mountStorage', async () => {
    const { wrapper } = mountView('admin')
    await flushPromises()
    await wrapper.find('[data-testid="tab-storage"]').trigger('click')
    await wrapper.find('[data-testid="mount-sda2"]').trigger('click')
    const input = wrapper.find('[data-testid="mountpoint-input"]')
    expect((input.element as HTMLInputElement).value).toBe('/mnt/sda2')
    await wrapper.find('[data-testid="confirm-ok"]').trigger('click')
    await flushPromises()
    expect(mocked.mountStorage).toHaveBeenCalledWith('/dev/sda2', '/mnt/sda2')
  })

  it('user 角色不显示挂载/卸载按钮与网络配置表单', async () => {
    const { wrapper } = mountView('user')
    await flushPromises()
    await wrapper.find('[data-testid="tab-storage"]').trigger('click')
    expect(wrapper.find('[data-testid^="mount-"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid^="unmount-"]').exists()).toBe(false)
    await wrapper.find('[data-testid="tab-network"]').trigger('click')
    expect(wrapper.find('[data-testid="network-form"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('eth0')
  })

  it('admin 提交静态 IP 表单调用 updateNetwork 并提示成功', async () => {
    const { wrapper } = mountView('admin')
    await flushPromises()
    await wrapper.find('[data-testid="tab-network"]').trigger('click')
    const form = wrapper.find('[data-testid="network-form"]')
    expect(form.exists()).toBe(true)
    await form.find('[data-testid="network-iface"]').setValue('eth0')
    await form.find('[data-testid="network-mode"]').setValue('static')
    await form.find('[data-testid="network-address"]').setValue('203.0.113.50/24')
    await form.find('[data-testid="network-gateway"]').setValue('203.0.113.1')
    await form.find('[data-testid="network-dns"]').setValue('203.0.113.53')
    await form.trigger('submit')
    await flushPromises()
    expect(mocked.updateNetwork).toHaveBeenCalledWith('eth0', {
      mode: 'static',
      address: '203.0.113.50/24',
      gateway: '203.0.113.1',
      dns: ['203.0.113.53'],
    })
    expect(wrapper.find('[data-testid="device-message"]').text()).toContain('网络配置已保存')
  })

  it('静态 IP 地址格式非法时前端阻止提交并提示', async () => {
    const { wrapper } = mountView('admin')
    await flushPromises()
    await wrapper.find('[data-testid="tab-network"]').trigger('click')
    const form = wrapper.find('[data-testid="network-form"]')
    await form.find('[data-testid="network-mode"]').setValue('static')
    await form.find('[data-testid="network-address"]').setValue('999.1.1.1')
    await form.trigger('submit')
    await flushPromises()
    expect(mocked.updateNetwork).not.toHaveBeenCalled()
    expect(wrapper.find('[data-testid="network-error"]').text()).toContain('IPv4')
  })

  it('API 报错显示错误提示且不崩溃', async () => {
    mocked.getDeviceInfo.mockRejectedValue(new Error('backend exploded'))
    mocked.getStorage.mockRejectedValue(new Error('storage failed'))
    const { wrapper } = mountView('admin')
    await flushPromises()
    const error = wrapper.find('[data-testid="error-overview"]')
    expect(error.exists()).toBe(true)
    expect(error.text()).toContain('backend exploded')
    // 页面其余部分仍可正常渲染。
    expect(wrapper.find('[data-testid="tab-storage"]').exists()).toBe(true)
  })
})
