import { describe, it, expect, vi, beforeAll, beforeEach, type Mock } from 'vitest'
import { mount } from '@vue/test-utils'
import uPlot from 'uplot'
import ResmonLineChart, {
  RESMON_CHART_POINTS,
  appendChartFrame,
  createChartWindow,
  type ResmonChartFrame,
} from './ResmonLineChart.vue'

/**
 * 有状态的假 uPlot：记录构造参数与 setData 收到的数据，供 value 回调按 u.data 读取；
 * 图例的真实渲染另见 ResmonLineChart.legend.test.ts（那里用真实 uPlot）。
 */
/** 假 uPlot 实例的形状。 */
interface FakeUplot {
  data: unknown
  cursor: { idx: number | null }
  setData: Mock<[next: unknown], void>
  setSize: Mock<[], void>
  destroy: Mock<[], void>
  setLegend: Mock<[opts: unknown], void>
}

const mocks = vi.hoisted(() => {
  function makeFakeUplot(data?: unknown): FakeUplot {
    const instance: FakeUplot = {
      data: data ?? [],
      cursor: { idx: null },
      setData: vi.fn<[next: unknown], void>(),
      setSize: vi.fn<[], void>(),
      destroy: vi.fn<[], void>(),
      setLegend: vi.fn<[opts: unknown], void>(),
    }
    instance.setData.mockImplementation((next) => {
      instance.data = next
    })
    return instance
  }
  return { makeFakeUplot }
})

// uPlot 在 jsdom 里无法测量尺寸；这里替换为记录调用的假构造函数，只验证数据与生命周期。
vi.mock('uplot', () => ({
  default: vi.fn<[options: unknown, data?: unknown], any>((_options, data) => mocks.makeFakeUplot(data)),
}))

/** 两条示例序列。 */
const series = [
  { label: '已用', color: '#2563eb' },
  { label: '可用', color: '#16a34a' },
]

/** 构造一拍数据。 */
function frame(ts: number, values: number[], valid = true): ResmonChartFrame {
  return { ts, values, valid }
}

/** 字节格式化（测试用的简化版）。 */
const gb = (v: number) => `${(v / 1e9).toFixed(1)} GB`

/** 最近一次创建的假 uPlot 实例。 */
function lastChart() {
  const results = vi.mocked(uPlot).mock.results
  return results[results.length - 1].value
}

/** 最近一次创建图表时传入的 options。 */
function lastOptions(): uPlot.Options {
  const calls = vi.mocked(uPlot).mock.calls
  return calls[calls.length - 1][0]
}

/** y 轴配置。 */
function yAxis() {
  const axis = lastOptions().axes?.[1]
  if (!axis) throw new Error('缺少 y 轴配置')
  return axis
}

/** 某条序列的 value 回调（图例格式化函数）。 */
function valueFn(seriesIdx: number) {
  const value = lastOptions().series?.[seriesIdx]?.value
  if (typeof value !== 'function') throw new Error(`序列 ${seriesIdx} 没有设置 value 函数`)
  return value as (self: uPlot, rawValue: number | null, seriesIdx: number, idx: number | null) => string | number
}

describe('appendChartFrame', () => {
  it('有效帧为每条序列追加一个点', () => {
    const win = appendChartFrame(createChartWindow(2), frame(100, [1, 2]))
    expect(win).toEqual({ x: [100], ys: [[1], [2]] })
  })

  it('无效帧沿用上一个点；窗口为空时忽略无效帧', () => {
    const empty = appendChartFrame(createChartWindow(2), frame(100, [0, 0], false))
    expect(empty).toEqual({ x: [], ys: [[], []] })

    const first = appendChartFrame(empty, frame(101, [1, 2]))
    const second = appendChartFrame(first, frame(104, [0, 0], false))
    expect(second).toEqual({ x: [101, 104], ys: [[1, 1], [2, 2]] })
  })

  it('有效帧中缺失的序列值也沿用上一个点', () => {
    const first = appendChartFrame(createChartWindow(2), frame(1, [5, 6]))
    const second = appendChartFrame(first, frame(4, [7]))
    expect(second.ys).toEqual([
      [5, 7],
      [6, 6],
    ])
  })

  it(`超过 ${RESMON_CHART_POINTS} 点时丢弃最旧的点`, () => {
    let win = createChartWindow(1)
    for (let i = 0; i < RESMON_CHART_POINTS + 5; i++) win = appendChartFrame(win, frame(i, [i]))
    expect(win.x).toHaveLength(RESMON_CHART_POINTS)
    expect(win.x[0]).toBe(5)
    expect(win.x[RESMON_CHART_POINTS - 1]).toBe(RESMON_CHART_POINTS + 4)
    expect(win.ys[0][0]).toBe(5)
  })

  it('不修改传入的窗口', () => {
    const win = createChartWindow(1)
    appendChartFrame(win, frame(1, [9]))
    expect(win).toEqual({ x: [], ys: [[]] })
  })
})

describe('ResmonLineChart', () => {
  beforeAll(() => {
    // 组件为测量轴宽会调用 canvas.getContext；jsdom 未实现会打印 Not implemented，这里让它返回 null 走字符数估算。
    vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(null)
  })

  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('按传入的序列创建 uPlot 并带首帧；新帧到达时 setData；卸载时 destroy', async () => {
    const mockedUplot = vi.mocked(uPlot)
    const wrapper = mount(ResmonLineChart, { props: { series, frame: frame(100, [10, 4]) } })

    expect(mockedUplot).toHaveBeenCalledTimes(1)
    const options = mockedUplot.mock.calls[0][0]
    expect(options.series.map((s) => s.label)).toEqual(['时间', '已用', '可用'])
    expect(options.series[1].stroke).toBe('#2563eb')
    expect(options.series[2].stroke).toBe('#16a34a')
    expect(mockedUplot.mock.calls[0][1]).toEqual([[100], [10], [4]])

    const chart = lastChart()
    await wrapper.setProps({ frame: frame(103, [20, 5]) })
    expect(chart.setData).toHaveBeenCalledWith([[100, 103], [10, 20], [4, 5]])

    wrapper.unmount()
    expect(chart.destroy).toHaveBeenCalledTimes(1)
  })

  it('无效帧到达时 setData 收到沿用上一个点的数据', async () => {
    const wrapper = mount(ResmonLineChart, { props: { series, frame: frame(100, [10, 4]) } })
    const chart = lastChart()
    await wrapper.setProps({ frame: frame(103, [0, 0], false) })
    expect(chart.setData).toHaveBeenCalledWith([[100, 103], [10, 10], [4, 4]])
  })

  it('yMax 为 100 时固定 y 轴范围为 0～100', () => {
    mount(ResmonLineChart, { props: { series, frame: null, yMax: 100 } })
    expect(vi.mocked(uPlot).mock.calls[0][0].scales?.y?.range).toEqual([0, 100])
  })

  it('frame 为 null 时不追加数据点', () => {
    mount(ResmonLineChart, { props: { series, frame: null } })
    expect(vi.mocked(uPlot).mock.calls[0][1]).toEqual([[], [], []])
  })

  describe('y 轴刻度', () => {
    it('传入 formatAxis 时刻度用它格式化：16e9 显示为「16.0 GB」而不是原始数值', () => {
      mount(ResmonLineChart, { props: { series, frame: frame(100, [16e9, 4e9]), formatAxis: gb } })
      const values = yAxis().values
      expect(typeof values).toBe('function')
      const format = values as (self: uPlot, splits: number[]) => string[]
      expect(format(lastChart(), [0, 8e9, 16e9])).toEqual(['0.0 GB', '8.0 GB', '16.0 GB'])
      expect(format(lastChart(), [16e9])[0]).not.toBe('16,000,000,000')
    })

    it('未传入 formatAxis 时保持 uPlot 默认的数值刻度', () => {
      mount(ResmonLineChart, { props: { series, frame: frame(100, [10, 4]) } })
      expect(yAxis().values).toBeUndefined()
    })

    it('y 轴宽度按格式化后的刻度文字测量，而不是固定像素，避免长文字被裁剪', () => {
      mount(ResmonLineChart, { props: { series, frame: frame(100, [10, 4]), formatAxis: gb } })
      const size = yAxis().size
      expect(typeof size).toBe('function')
      const measure = size as (self: uPlot, values: string[], axisIdx: number, cycleNum: number) => number
      const narrow = measure(lastChart(), ['1 GB', '2 GB'], 1, 0)
      const wide = measure(lastChart(), ['1000.0 KB/s', '2000.0 KB/s'], 1, 0)
      expect(wide).toBeGreaterThan(narrow)
      // 至少容得下刻度文字（每字符按 7px 估算）加上 uPlot 的刻度线、间距与余量。
      expect(wide).toBeGreaterThanOrEqual('1000.0 KB/s'.length * 7 + (5 + 10 + 5))
      // uPlot 首次计算尺寸时刻度文字尚未生成，传 null，此时回落到默认宽度而不报错。
      expect(measure(lastChart(), null as unknown as string[], 1, 0)).toBe(50)
      // 未传 formatAxis 时 uPlot 传的是默认的数字刻度，也要能测出有限宽度。
      const numeric = measure(lastChart(), [0, 25, 50, 75, 100] as unknown as string[], 1, 0)
      expect(Number.isFinite(numeric)).toBe(true)
      expect(numeric).toBeGreaterThanOrEqual('100'.length * 7 + (5 + 10 + 5))
    })
  })

  describe('图例', () => {
    it('value 回调在无光标（idx 为 null）时返回最新点的格式化值，而不是「—」', () => {
      mount(ResmonLineChart, {
        props: { series, frame: frame(100, [16e9, 4e9]), formatValue: (v) => `${v / 1e9} GB` },
      })
      const chart = lastChart()
      expect(valueFn(1)(chart, null, 1, null)).toBe('16 GB')
      expect(valueFn(2)(chart, null, 2, null)).toBe('4 GB')
    })

    it('悬停时返回光标所在点的值；缺口点显示「—」', async () => {
      const wrapper = mount(ResmonLineChart, {
        props: { series, frame: frame(100, [16e9, 4e9]), formatValue: (v) => `${v / 1e9} GB` },
      })
      await wrapper.setProps({ frame: frame(103, [17e9, 3e9]) })
      const chart = lastChart()
      expect(valueFn(1)(chart, 16e9, 1, 0)).toBe('16 GB')
      expect(valueFn(1)(chart, 17e9, 1, 1)).toBe('17 GB')
      expect(valueFn(1)(chart, null, 1, 1)).toBe('—')
    })

    it('窗口为空时无光标的 value 返回「—」', () => {
      mount(ResmonLineChart, {
        props: { series, frame: frame(100, [0, 0], false), formatValue: (v) => `${v / 1e9} GB` },
      })
      expect(valueFn(1)(lastChart(), null, 1, null)).toBe('—')
    })

    it('新数据写入后在无悬停时显式把图例刷新到最新点；鼠标悬停中则不打扰', async () => {
      const wrapper = mount(ResmonLineChart, { props: { series, frame: frame(100, [10, 4]) } })
      const chart = lastChart()
      // uPlot 初始不会刷新图例，创建后要显式刷新一次。
      expect(chart.setLegend).toHaveBeenCalledWith({ idx: 0 })

      await wrapper.setProps({ frame: frame(103, [20, 5]) })
      expect(chart.setLegend).toHaveBeenLastCalledWith({ idx: 1 })

      // 鼠标正在悬停（cursor.idx 非 null）时由 uPlot 自己维护图例，不再覆盖。
      chart.cursor.idx = 1
      const callsBefore = chart.setLegend.mock.calls.length
      await wrapper.setProps({ frame: frame(106, [30, 6]) })
      expect(chart.setLegend.mock.calls.length).toBe(callsBefore)
    })

    it('窗口为空（首帧无效）时显式刷新图例为「—」而不是 uPlot 初始的「--」', () => {
      mount(ResmonLineChart, { props: { series, frame: frame(100, [0, 0], false) } })
      // idx 传空对象：uPlot 会以「无光标」形态调用 value，由窗口为空返回「—」。
      expect(lastChart().setLegend).toHaveBeenCalledWith({})
    })
  })
})
