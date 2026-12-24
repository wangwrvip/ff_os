import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, type VueWrapper } from '@vue/test-utils'
import { nextTick } from 'vue'
import { createPinia, setActivePinia } from 'pinia'
import ResourceMonitorView from './ResourceMonitorView.vue'
import * as resmonApi from '../api/resmon'
import { useAuthStore } from '../stores/auth'
import type { ResmonDetail, ResmonProcessList } from '../api/resmon'

// 隔离接口模块：主视图测试不请求真实后端。
vi.mock('../api/resmon', () => ({
  getResmonSummary: vi.fn(),
  getResmonProcesses: vi.fn(),
  getResmonHistory: vi.fn(),
}))

const mockedApi = vi.mocked(resmonApi)

/** 单位换算常量。 */
const MiB = 1024 ** 2
const GiB = 1024 ** 3

/** 构造一份完整的资源详情；overrides 覆盖部分字段。 */
function makeDetail(overrides: Partial<ResmonDetail> = {}): ResmonDetail {
  return {
    hostname: 'nas',
    uptimeSec: 93784,
    ratesValid: true,
    cpu: { model: 'Intel N100', sockets: 1, cores: 4, threads: 4 },
    cpuTimes: { usage: 23.456, user: 10.1, system: 8.2, iowait: 3.3, other: 1.8 },
    load1: 0.52,
    load5: 0.31,
    load15: 0.18,
    mem: {
      total: 8 * GiB,
      used: 3 * GiB,
      free: 4 * GiB,
      available: 5 * GiB,
      cached: 1.5 * GiB,
      buffers: 0.2 * GiB,
      swapTotal: 2 * GiB,
      swapUsed: 0.5 * GiB,
      swapFree: 1.5 * GiB,
    },
    disks: [
      { device: '/dev/sda1', mount: '/', total: 100 * GiB, used: 40 * GiB, readBps: MiB, writeBps: 0, busyPct: 12.5, tracked: true },
    ],
    networks: [
      { name: 'eth0', receive: 2048, transmit: 1024, rxBytes: 1e9, txBytes: 2e9, virtual: false },
      { name: 'eth1', receive: 1024, transmit: 1024, rxBytes: 3e9, txBytes: 4e9, virtual: false },
    ],
    temperatures: [{ name: 'coretemp', celsius: 42.5 }],
    ...overrides,
  }
}

/** 构造一份进程列表。 */
function makeList(): ResmonProcessList {
  return {
    valid: true,
    processes: [
      { pid: 1, name: 'systemd', user: 'root', state: 'S', cpu: 0.5, memory: 10 * MiB, readBps: 0, writeBps: 0 },
      { pid: 420, name: 'node', user: 'alice', state: 'R', cpu: 12.3, memory: 300 * MiB, readBps: 1024, writeBps: 2048 },
    ],
  }
}

/** 以指定角色挂载主视图；曲线组件打桩，避免依赖 uPlot 渲染。 */
function mountView(role: 'admin' | 'user' = 'admin'): VueWrapper<any> {
  const pinia = createPinia()
  setActivePinia(pinia)
  const auth = useAuthStore()
  auth.user = { id: role === 'admin' ? 1 : 2, username: role === 'admin' ? 'admin' : 'alice', role }
  return mount(ResourceMonitorView, {
    global: { plugins: [pinia], stubs: { ResmonLineChart: true } },
  })
}

/** 让已排队的 Promise 与 Vue 渲染队列跑完（假定时器下 flushPromises 不可用）。 */
async function flush(): Promise<void> {
  await vi.advanceTimersByTimeAsync(0)
  await nextTick()
}

/** 点击一个元素并等待渲染。 */
async function click(wrapper: VueWrapper<any>, selector: string): Promise<void> {
  await wrapper.find(selector).trigger('click')
  await flush()
}

describe('ResourceMonitorView', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.clearAllMocks()
    mockedApi.getResmonSummary.mockResolvedValue(makeDetail())
    mockedApi.getResmonProcesses.mockResolvedValue(makeList())
    // 历史接口默认返回空点集；范围栏测试会覆盖。
    ;(mockedApi as any).getResmonHistory?.mockResolvedValue?.([])
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('默认打开「性能 › 概览」并只启动 summary 轮询，每 3 秒请求一次', async () => {
    const wrapper = mountView()
    await flush()
    expect(wrapper.attributes('data-testid')).toBe('resource-monitor-view')
    expect(wrapper.classes()).toContain('resource-monitor-view')
    expect(wrapper.find('[data-testid="section-performance"]').classes()).toContain('active')
    expect(wrapper.find('[data-testid="tab-overview"]').classes()).toContain('active')
    expect(wrapper.find('[data-testid="overview-hostname"]').text()).toBe('nas')

    expect(mockedApi.getResmonSummary).toHaveBeenCalledTimes(1)
    expect(mockedApi.getResmonProcesses).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(3000)
    expect(mockedApi.getResmonSummary).toHaveBeenCalledTimes(2)
    expect(mockedApi.getResmonProcesses).not.toHaveBeenCalled()
  })

  it('切到「进程」分区后停止 summary 轮询并启动 processes 轮询；切回后反过来', async () => {
    const wrapper = mountView()
    await flush()
    await click(wrapper, '[data-testid="section-processes"]')

    expect(wrapper.find('[data-testid="section-processes"]').classes()).toContain('active')
    expect(wrapper.find('[data-testid="process-table"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="overview-hostname"]').exists()).toBe(false)
    expect(mockedApi.getResmonProcesses).toHaveBeenCalledTimes(1)

    await vi.advanceTimersByTimeAsync(6000)
    expect(mockedApi.getResmonSummary).toHaveBeenCalledTimes(1)
    expect(mockedApi.getResmonProcesses).toHaveBeenCalledTimes(3)

    await click(wrapper, '[data-testid="section-performance"]')
    expect(mockedApi.getResmonSummary).toHaveBeenCalledTimes(2)
    await vi.advanceTimersByTimeAsync(6000)
    expect(mockedApi.getResmonSummary).toHaveBeenCalledTimes(4)
    expect(mockedApi.getResmonProcesses).toHaveBeenCalledTimes(3)
  })

  it('子标签 CPU / 内存 / 网络显示对应面板的指标与曲线位置', async () => {
    const wrapper = mountView()
    await flush()

    await click(wrapper, '[data-testid="tab-cpu"]')
    expect(wrapper.find('[data-testid="tab-cpu"]').classes()).toContain('active')
    const cpu = wrapper.find('[data-testid="panel-cpu"]')
    expect(cpu.text()).toContain('Intel N100')
    expect(cpu.text()).toContain('0.52 / 0.31 / 0.18')
    expect(cpu.text()).toContain('coretemp')
    expect(cpu.text()).toContain('42.5 °C')
    expect(cpu.find('[data-testid="cpu-usage"]').text()).toBe('23.5%')
    expect(cpu.find('[data-testid="cpu-iowait"]').text()).toBe('3.3%')
    expect(cpu.find('resmon-line-chart-stub').exists()).toBe(true)

    await click(wrapper, '[data-testid="tab-memory"]')
    const memory = wrapper.find('[data-testid="panel-memory"]')
    expect(memory.find('[data-testid="memory-total"]').text()).toBe('8.0 GB')
    expect(memory.find('[data-testid="memory-used"]').text()).toBe('3.0 GB')
    expect(memory.find('[data-testid="memory-available"]').text()).toBe('5.0 GB')
    expect(memory.find('[data-testid="memory-cached"]').text()).toBe('1.5 GB')
    expect(memory.find('[data-testid="memory-swap"]').text()).toBe('512.0 MB / 2.0 GB')
    expect(memory.find('[data-testid="memory-bar"]').exists()).toBe(true)
    expect(memory.find('resmon-line-chart-stub').exists()).toBe(true)

    await click(wrapper, '[data-testid="tab-network"]')
    const network = wrapper.find('[data-testid="panel-network"]')
    expect(network.find('[data-testid="nic-card-eth0"]').text()).toContain('2.0 KB/s')
    expect(network.find('[data-testid="nic-card-eth1"]').text()).toContain('1.0 KB/s')
    expect(network.find('[data-testid="nic-card-__all__"]').classes()).toContain('active')
    expect(network.find('resmon-line-chart-stub').exists()).toBe(true)

    await click(wrapper, '[data-testid="tab-disk"]')
    const disk = wrapper.find('[data-testid="panel-disk"]')
    expect(disk.find('[data-testid="disk-detail-table"]').exists()).toBe(true)
    expect(disk.find('[data-testid="disk-detail-read"]').text()).toBe('1.0 MB/s')
    expect(disk.find('resmon-line-chart-stub').exists()).toBe(true)
  })

  it('各子标签曲线区含范围栏：实时 / 1 小时 / 6 小时 / 24 小时 / 7 天，切历史档查询 resmon/history', async () => {
    mockedApi.getResmonHistory?.mockResolvedValue?.([{ ts: 1700000000, avg: 1, max: 1 }])
    const wrapper = mountView()
    await flush()
    await click(wrapper, '[data-testid="tab-cpu"]')
    const ranges = wrapper.findAll('[data-testid^="range-"]').map((b) => b.text())
    expect(ranges).toEqual(expect.arrayContaining(['实时', '1 小时', '6 小时', '24 小时', '7 天']))
    expect(wrapper.find('[data-testid="range-live"]').classes()).toContain('active')

    await click(wrapper, '[data-testid="range-1h"]')
    expect(wrapper.find('[data-testid="range-1h"]').classes()).toContain('active')
    expect(mockedApi.getResmonHistory).toHaveBeenCalledTimes(1)
    expect(mockedApi.getResmonHistory.mock.calls[0][0]).toBe('cpu.usage')
  })

  it('历史档查询返回空点集时仍以历史模式绘制空图（占位序列），不回退到实时曲线', async () => {
    mockedApi.getResmonHistory?.mockResolvedValue?.([])
    const wrapper = mountView()
    await flush()
    await click(wrapper, '[data-testid="tab-cpu"]')
    const liveChart = wrapper.findComponent({ name: 'ResmonLineChart' })
    expect(liveChart.props('history')).toBeUndefined()

    await click(wrapper, '[data-testid="range-1h"]')
    const historyChart = wrapper.findComponent({ name: 'ResmonLineChart' })
    expect(historyChart.props('history')).toEqual([{ label: 'CPU 使用率', color: '#2563eb', x: [], y: [] }])

    await click(wrapper, '[data-testid="range-live"]')
    expect(wrapper.findComponent({ name: 'ResmonLineChart' }).props('history')).toBeUndefined()
  })

  it('网络面板点击网卡卡片后切换选中，曲线标题改为该网卡', async () => {
    const wrapper = mountView()
    await flush()
    await click(wrapper, '[data-testid="tab-network"]')
    expect(wrapper.find('[data-testid="network-chart-title"]').text()).toBe('全部网卡合计')
    await click(wrapper, '[data-testid="nic-card-eth1"]')
    expect(wrapper.find('[data-testid="nic-card-eth1"]').classes()).toContain('active')
    expect(wrapper.find('[data-testid="nic-card-__all__"]').classes()).not.toContain('active')
    expect(wrapper.find('[data-testid="network-chart-title"]').text()).toBe('eth1')
  })

  it('ratesValid 为 false 的一拍在 CPU 面板显示「—」，负载与温度照常显示', async () => {
    const wrapper = mountView()
    await flush()
    await click(wrapper, '[data-testid="tab-cpu"]')
    mockedApi.getResmonSummary.mockResolvedValue(
      makeDetail({ ratesValid: false, cpuTimes: { usage: 0, user: 0, system: 0, iowait: 0, other: 0 } }),
    )
    await vi.advanceTimersByTimeAsync(3000)
    await flush()
    const cpu = wrapper.find('[data-testid="panel-cpu"]')
    expect(cpu.find('[data-testid="cpu-usage"]').text()).toBe('—')
    expect(cpu.find('[data-testid="cpu-iowait"]').text()).toBe('—')
    expect(cpu.text()).toContain('0.52 / 0.31 / 0.18')
    expect(cpu.text()).toContain('42.5 °C')
  })

  it('summary 请求失败时保留上次数据并显示错误提示，恢复后提示消失', async () => {
    const wrapper = mountView()
    await flush()
    mockedApi.getResmonSummary.mockRejectedValueOnce(new Error('服务不可用'))
    await vi.advanceTimersByTimeAsync(3000)
    await flush()
    expect(wrapper.find('[data-testid="overview-hostname"]').text()).toBe('nas')
    expect(wrapper.find('[data-testid="panel-error"]').text()).toContain('服务不可用')

    await vi.advanceTimersByTimeAsync(3000)
    await flush()
    expect(wrapper.find('[data-testid="panel-error"]').exists()).toBe(false)
  })

  it('非管理员打开「进程」分区时显示提示且不请求进程列表', async () => {
    const wrapper = mountView('user')
    await flush()
    await click(wrapper, '[data-testid="section-processes"]')
    expect(wrapper.text()).toContain('仅管理员可查看进程列表')
    expect(wrapper.find('[data-testid="process-table"]').exists()).toBe(false)
    await vi.advanceTimersByTimeAsync(6000)
    expect(mockedApi.getResmonProcesses).not.toHaveBeenCalled()
    // 性能数据登录即可查看。
    expect(mockedApi.getResmonSummary).toHaveBeenCalledTimes(1)
  })

  it('卸载后停止轮询', async () => {
    const wrapper = mountView()
    await flush()
    wrapper.unmount()
    await vi.advanceTimersByTimeAsync(6000)
    expect(mockedApi.getResmonSummary).toHaveBeenCalledTimes(1)
  })
})
