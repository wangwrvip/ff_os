import { describe, it, expect, vi } from 'vitest'
import { mount, type VueWrapper } from '@vue/test-utils'
import ResmonMemory from './ResmonMemory.vue'
import type { ResmonDetail } from '../../api/resmon'

// 内存面板只通过 props 接收数据；这里仍然隔离接口模块，防止误触真实网络。
vi.mock('../../api/resmon', () => ({
  getResmonSummary: vi.fn(),
  getResmonProcesses: vi.fn(),
}))

/** 单位换算常量。 */
const GiB = 1024 ** 3

/** 构造一份只关心 mem 的资源详情；overrides 覆盖部分字段。 */
function makeDetail(overrides: Partial<ResmonDetail> = {}): ResmonDetail {
  return {
    hostname: 'nas',
    uptimeSec: 1,
    ratesValid: true,
    cpu: { model: '', sockets: 0, cores: 0, threads: 0 },
    cpuTimes: { usage: 0, user: 0, system: 0, iowait: 0, other: 0 },
    load1: 0,
    load5: 0,
    load15: 0,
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
    disks: [],
    networks: [],
    temperatures: [],
    ...overrides,
  }
}

/** 挂载内存面板；曲线组件打桩，通过 props 检查传给图表的配置。 */
function mountMemory(detail: ResmonDetail | null): VueWrapper<any> {
  return mount(ResmonMemory, {
    props: { detail },
    global: { stubs: { ResmonLineChart: true } },
  })
}

/** 曲线组件（已打桩）的 props。 */
function chartProps(wrapper: VueWrapper<any>) {
  return wrapper.findComponent({ name: 'ResmonLineChart' }).props()
}

/** 分段进度条各段的宽度百分比。 */
function segmentWidths(wrapper: VueWrapper<any>): number[] {
  return wrapper
    .findAll('[data-testid="memory-bar"] .seg')
    .map((seg) => parseFloat((seg.element as HTMLElement).style.width))
}

describe('ResmonMemory', () => {
  it('曲线传入字节格式的纵轴刻度函数与图例格式化函数', () => {
    const props = chartProps(mountMemory(makeDetail()))
    expect(props.formatAxis(16e9)).toBe('14.9 GB')
    expect(props.formatValue(3 * GiB)).toBe('3.0 GB')
    // 曲线数据是已用与可用的字节数。
    expect(props.frame).toMatchObject({ valid: true, values: [3 * GiB, 5 * GiB] })
  })

  it('分段进度条三段（已用 / 缓存 / 空闲）之和等于总量', () => {
    const wrapper = mountMemory(makeDetail())
    // 已用 3G / 总量 8G = 37.5%；缓存 1.5G = 18.75% → 18.8%；空闲 (5G − 1.5G) = 43.75% → 43.8%。
    const widths = segmentWidths(wrapper)
    expect(widths).toHaveLength(3)
    expect(widths[0]).toBeCloseTo(37.5, 0)
    expect(widths[1]).toBeCloseTo(18.8, 0)
    expect(widths[2]).toBeCloseTo(43.8, 0)
    // 百分比各保留 1 位小数，允许 0.2 的舍入误差。
    expect(widths.reduce((acc, w) => acc + w, 0)).toBeCloseTo(100, 0)
  })

  it('缓存超过可用时，缓存段只取可用部分，三段之和仍等于总量', () => {
    const mem = makeDetail().mem
    const wrapper = mountMemory(makeDetail({ mem: { ...mem, cached: 6 * GiB, available: 5 * GiB } }))
    const widths = segmentWidths(wrapper)
    expect(widths[1]).toBeCloseTo((5 / 8) * 100, 0)
    expect(widths[2]).toBe(0)
    expect(widths.reduce((acc, w) => acc + w, 0)).toBeCloseTo(100, 0)
    // 图例里缓存段显示的也是截断后的值。
    expect(wrapper.text()).toContain('缓存 5.0 GB')
  })

  it('ratesValid 为 false 时曲线帧无效（图例显示「—」），容量指标照常显示', () => {
    const wrapper = mountMemory(makeDetail({ ratesValid: false }))
    expect(chartProps(wrapper).frame).toMatchObject({ valid: false, values: [] })
    expect(wrapper.find('[data-testid="memory-total"]').text()).toBe('8.0 GB')
    expect(wrapper.find('[data-testid="memory-used"]').text()).toBe('3.0 GB')
    expect(wrapper.find('[data-testid="memory-swap"]').text()).toBe('512.0 MB / 2.0 GB')
  })

  it('detail 为 null 时显示加载提示且不渲染曲线', () => {
    const wrapper = mountMemory(null)
    expect(wrapper.text()).toContain('加载中')
    expect(wrapper.findComponent({ name: 'ResmonLineChart' }).exists()).toBe(false)
  })
})
