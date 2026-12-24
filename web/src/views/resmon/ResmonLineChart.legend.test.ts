import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { mount, type VueWrapper } from '@vue/test-utils'
import type uPlot from 'uplot'
import ResmonLineChart, { type ResmonChartFrame, type ResmonChartSeries } from './ResmonLineChart.vue'
import { formatBytes } from '../../stores/metrics'

/**
 * 用真实 uPlot 验证图例与 y 轴刻度的实际渲染。
 * 其它测试把 uPlot 替换成假构造函数，发现不了「图例显示 --」「刻度被裁剪」这类只有真实渲染才会暴露的问题。
 * jsdom 没有 canvas：用一个记录调用的假 2D 上下文代替（measureText 按字符数估宽），并补上绘制路径所需的 Path2D。
 */

/** 捕获的真实 uPlot 实例，供模拟鼠标移动。 */
const created = vi.hoisted(() => ({ instances: [] as uPlot[] }))

// 保留真实 uPlot，只是在构造时记录实例。
vi.mock('uplot', async (importOriginal) => {
  const actual = (await importOriginal()) as { default: typeof uPlot }
  const Real = actual.default
  return {
    default: class extends Real {
      constructor(options: uPlot.Options, data?: uPlot.AlignedData, then?: HTMLElement) {
        super(options, data, then)
        created.instances.push(this as unknown as uPlot)
      }
    },
  }
})

/** 画布上绘制的文字：内容、x 坐标与估算宽度。 */
const drawn: Array<{ text: string; x: number; width: number }> = []

/** 假 2D 上下文：measureText 每字符 7px，fillText 记录调用，其余为空操作。 */
const fakeCtx = new Proxy<Record<string, unknown>>(
  {},
  {
    get: (_target, prop) => {
      if (prop === 'measureText') return (text: string) => ({ width: String(text).length * 7 })
      if (prop === 'fillText')
        return (text: string, x: number) => {
          drawn.push({ text: String(text), x, width: String(text).length * 7 })
        }
      return () => {}
    },
    set: () => true,
  },
)

/** 两条示例序列。 */
const series = [
  { label: '已用', color: '#2563eb' },
  { label: '可用', color: '#16a34a' },
]

/** 等待 uPlot 用 microtask 排队的提交跑完。 */
const tick = () => new Promise<void>((resolve) => setTimeout(resolve, 0))

/** 本次测试挂载的组件，afterEach 统一卸载。 */
let wrappers: VueWrapper<any>[] = []

/** 图表组件的 props（与组件定义一致，便于以对象形式传入）。 */
interface ChartProps {
  series: ResmonChartSeries[]
  frame: ResmonChartFrame | null
  yMax?: number
  formatValue?: (value: number) => string
  formatAxis?: (value: number) => string
}

/** 挂载真实图表并等待首次提交。 */
async function mountChart(props: ChartProps): Promise<VueWrapper<any>> {
  const wrapper = mount(ResmonLineChart, { props, attachTo: document.body })
  wrappers.push(wrapper)
  await tick()
  return wrapper
}

/** 图例表格的全部文字（各单元格无分隔拼接，如「时间…已用14.9 GB可用3.7 GB」）。 */
function legendText(wrapper: VueWrapper<any>): string {
  return wrapper.find('.u-legend').text()
}

/** 最近一个真实 uPlot 实例。 */
function lastUplot(): uPlot {
  return created.instances[created.instances.length - 1]
}

describe('ResmonLineChart（真实 uPlot 渲染）', () => {
  beforeEach(() => {
    drawn.length = 0
    created.instances.length = 0
    wrappers = []
    Object.defineProperty(HTMLCanvasElement.prototype, 'getContext', { configurable: true, value: () => fakeCtx })
    vi.stubGlobal(
      'Path2D',
      class {
        moveTo() {}
        lineTo() {}
        arc() {}
        rect() {}
        closePath() {}
      },
    )
  })

  afterEach(() => {
    for (const wrapper of wrappers) wrapper.unmount()
    vi.unstubAllGlobals()
  })

  it('无悬停时图例显示每条序列最新点的格式化值，而不是 uPlot 初始的「--」', async () => {
    const wrapper = await mountChart({
      series,
      frame: { ts: 100, values: [16e9, 4e9], valid: true },
      formatValue: (v: number) => formatBytes(v),
    })
    // 16e9 字节 = 14.9 GB，4e9 字节 = 3.7 GB。
    expect(legendText(wrapper)).toContain('已用14.9 GB')
    expect(legendText(wrapper)).toContain('可用3.7 GB')
    // 序列值不再是 uPlot 初始的「--」（「时间」栏无悬停时由 uPlot 自行显示占位，不在此断言范围）。
    expect(legendText(wrapper)).not.toMatch(/已用--|可用--/)
  })

  it('新帧到达后图例随之更新为新的最新点', async () => {
    const wrapper = await mountChart({
      series,
      frame: { ts: 100, values: [16e9, 4e9], valid: true },
      formatValue: (v: number) => formatBytes(v),
    })
    await wrapper.setProps({ frame: { ts: 103, values: [17e9, 3e9], valid: true } })
    await tick()
    expect(legendText(wrapper)).toContain('已用15.8 GB')
    expect(legendText(wrapper)).toContain('可用2.8 GB')
  })

  it('鼠标移出图表后图例恢复为最新点的值，而不是「--」', async () => {
    const wrapper = await mountChart({
      series,
      frame: { ts: 100, values: [16e9, 4e9], valid: true },
      formatValue: (v: number) => formatBytes(v),
    })
    const u = lastUplot()
    // 模拟鼠标悬停到第一个点，再移出。
    u.setCursor({ left: 10, top: 10 })
    await tick()
    u.setCursor({ left: -10, top: -10 })
    await tick()
    expect(u.cursor.idx).toBeNull()
    expect(legendText(wrapper)).toContain('已用14.9 GB')
    expect(legendText(wrapper)).not.toMatch(/已用--|可用--/)
  })

  it('窗口为空（首帧无效）时图例的序列值显示「—」', async () => {
    const wrapper = await mountChart({
      series,
      frame: { ts: 100, values: [0, 0], valid: false },
      formatValue: (v: number) => formatBytes(v),
    })
    expect(legendText(wrapper)).toContain('已用—')
    expect(legendText(wrapper)).toContain('可用—')
    expect(legendText(wrapper)).not.toMatch(/已用--|可用--/)
  })

  it('y 轴刻度用 formatAxis 格式化，并完整绘制在画布内（文字左端不越出 0）', async () => {
    await mountChart({
      series,
      frame: { ts: 100, values: [16e9, 4e9], valid: true },
      formatValue: (v: number) => formatBytes(v),
      formatAxis: (v: number) => formatBytes(v),
    })
    const yTicks = drawn.filter((d) => d.text.endsWith('GB'))
    expect(yTicks.length).toBeGreaterThan(0)
    // 没有任何千分位形式的原始字节值（如 16,000,000,000）。
    expect(drawn.filter((d) => /^\d{1,3}(,\d{3})+$/.test(d.text))).toHaveLength(0)
    // 每个刻度文字的左端都在画布内。
    for (const tickText of yTicks) {
      expect(tickText.x - tickText.width).toBeGreaterThanOrEqual(0)
    }
  })

  it('速率刻度文字较长时同样完整绘制在画布内', async () => {
    await mountChart({
      series,
      frame: { ts: 100, values: [3_000_000, 1_500_000], valid: true },
      formatValue: (v: number) => `${(v / 1024).toFixed(1)} KB/s`,
      formatAxis: (v: number) => `${(v / 1024).toFixed(1)} KB/s`,
    })
    const yTicks = drawn.filter((d) => d.text.endsWith('KB/s'))
    expect(yTicks.length).toBeGreaterThan(0)
    expect(yTicks.some((d) => d.text.length >= 10)).toBe(true)
    for (const tickText of yTicks) {
      expect(tickText.x - tickText.width).toBeGreaterThanOrEqual(0)
    }
  })

  it('不传 formatAxis（CPU 百分比曲线）时 y 轴用默认数字刻度，轴宽为有限值且文字完整', async () => {
    await mountChart({
      series: [{ label: '总使用率', color: '#2563eb' }],
      frame: { ts: 100, values: [23.5], valid: true },
      yMax: 100,
      formatValue: (v: number) => `${v.toFixed(1)}%`,
    })
    const yTicks = drawn.filter((d) => /^\d+(\.\d+)?$/.test(d.text) && d.x < 100)
    expect(yTicks.length).toBeGreaterThan(0)
    for (const tickText of yTicks) {
      expect(Number.isFinite(tickText.x)).toBe(true)
      expect(tickText.x - tickText.width).toBeGreaterThanOrEqual(0)
    }
    // 图例显示最新点的百分比。
    expect(legendText(wrappers[wrappers.length - 1])).toContain('总使用率23.5%')
  })
})
