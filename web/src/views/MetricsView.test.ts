import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { nextTick } from 'vue'
import { createPinia, setActivePinia } from 'pinia'
import MetricsView from './MetricsView.vue'
import * as metricsApi from '../api/metrics'
import * as wsApi from '../api/ws'
import type { Snapshot } from '../api/metrics'

// 隔离网络接口、WebSocket 与 uPlot 渲染。
vi.mock('../api/metrics', () => ({
  getCurrentMetrics: vi.fn(),
  getMetricsHistory: vi.fn(),
}))
vi.mock('../api/ws', () => ({
  connectMetricsSocket: vi.fn(),
}))
vi.mock('uplot', () => ({
  default: vi.fn(() => ({ setData: vi.fn(), setSize: vi.fn(), destroy: vi.fn() })),
}))

const mockedApi = vi.mocked(metricsApi)
const mockedWs = vi.mocked(wsApi)

/** 构造完整快照；overrides 覆盖部分字段。 */
function makeSnapshot(overrides: Partial<Snapshot> = {}): Snapshot {
  return {
    ts: 1700000000,
    cpuUsage: 25,
    load1: 0.5,
    load5: 0.25,
    load15: 0.1,
    memTotal: 4 * 1024 * 1024 * 1024,
    memUsed: 2 * 1024 * 1024 * 1024,
    memAvailable: 2 * 1024 * 1024 * 1024,
    swapTotal: 0,
    swapUsed: 0,
    disks: [],
    networks: [{ name: 'eth0', rxBps: 100, txBps: 200 }],
    temperatures: [{ name: 'cpu', celsius: 42 }],
    uptimeSec: 3661,
    processCount: 10,
    ...overrides,
  }
}

describe('MetricsView', () => {
  let pushSnapshot: ((snap: Snapshot) => void) | null
  let closeSocket: ReturnType<typeof vi.fn>

  beforeEach(() => {
    vi.clearAllMocks()
    vi.spyOn(Date, 'now').mockReturnValue(1700000000 * 1000)
    pushSnapshot = null
    closeSocket = vi.fn()
    mockedApi.getCurrentMetrics.mockResolvedValue(makeSnapshot())
    mockedApi.getMetricsHistory.mockResolvedValue([{ ts: 1700000000, avg: 25, max: 30 }])
    mockedWs.connectMetricsSocket.mockImplementation((cb: (snap: Snapshot) => void) => {
      pushSnapshot = cb
      return { close: closeSocket }
    })
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  /** 挂载 MetricsView 并等待初始加载完成。 */
  async function mountView() {
    const pinia = createPinia()
    setActivePinia(pinia)
    const wrapper = mount(MetricsView, { global: { plugins: [pinia] } })
    await flushPromises()
    await nextTick()
    return wrapper
  }

  it('渲染 CPU 卡片显示 25% 并展示其它概览信息', async () => {
    const wrapper = await mountView()
    expect(wrapper.find('[data-testid="cpu-usage"]').text()).toContain('25%')
    expect(wrapper.text()).toContain('2.0 GB')
    expect(wrapper.text()).toContain('42.0 °C')
    expect(wrapper.findAll('[data-testid^="chart-"]').length).toBeGreaterThanOrEqual(4)
  })

  it('切换范围触发 loadHistory("cpu.usage", ...) 且时间窗口匹配', async () => {
    const wrapper = await mountView()
    await wrapper.find('[data-testid="range-6h"]').trigger('click')
    await flushPromises()
    const cpuCalls = mockedApi.getMetricsHistory.mock.calls.filter((call) => call[0] === 'cpu.usage')
    expect(cpuCalls.length).toBeGreaterThanOrEqual(2)
    const last = cpuCalls[cpuCalls.length - 1]
    expect(last[1]).toBe(1700000000 - 6 * 3600)
    expect(last[2]).toBe(1700000000)
  })

  it('历史多标签按标签分序列绘制（不再按同一时间戳覆盖）', async () => {
    mockedApi.getMetricsHistory.mockImplementation(async (metric) => {
      if (metric === 'net.rx_bps') {
        return [
          { ts: 1700000000, label: 'eth0', avg: 10, max: 10 },
          { ts: 1700000000, label: 'lo', avg: 1, max: 1 },
        ]
      }
      return [{ ts: 1700000000, label: '', avg: 5, max: 5 }]
    })
    const uplotMod = await import('uplot')
    const mockedUplot = vi.mocked(uplotMod.default)
    await mountView()
    const seriesLabels = mockedUplot.mock.calls.flatMap((call) =>
      ((call[0] as { series?: Array<{ label?: string }> }).series ?? []).map((s) => s.label),
    )
    expect(seriesLabels).toContain('接收 (eth0)')
    expect(seriesLabels).toContain('接收 (lo)')
  })

  it('WebSocket 推送快照后卡片实时更新，卸载时关闭连接', async () => {
    const wrapper = await mountView()
    expect(wrapper.find('[data-testid="cpu-usage"]').text()).toContain('25%')
    expect(pushSnapshot).not.toBeNull()
    pushSnapshot?.(makeSnapshot({ cpuUsage: 50, ts: 1700000001 }))
    await nextTick()
    expect(wrapper.find('[data-testid="cpu-usage"]').text()).toContain('50%')
    wrapper.unmount()
    expect(closeSocket).toHaveBeenCalled()
  })
})
