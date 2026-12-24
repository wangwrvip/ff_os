import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { nextTick, ref } from 'vue'
import { flushPromises } from '@vue/test-utils'
import * as resmonApi from '../../api/resmon'
import {
  placeholderHistoryChartSeries,
  resolveHistorySeries,
  toHistoryChartSeries,
  useResmonHistory,
  type HistoryMetricDef,
} from './useResmonHistory'
import type { ResmonRangeKey } from './resmonRange'

vi.mock('../../api/resmon', () => ({
  getResmonHistory: vi.fn(),
}))

const mockedApi = vi.mocked(resmonApi)

const CPU_DEFS: HistoryMetricDef[] = [{ metric: 'cpu.usage', label: 'CPU 使用率', color: '#2563eb' }]

describe('resolveHistorySeries', () => {
  it('无标签点按基础定义输出一条序列', () => {
    const out = resolveHistorySeries(CPU_DEFS, {
      'cpu.usage': [
        { ts: 60, label: '', avg: 10, max: 20 },
        { ts: 120, label: '', avg: 30, max: 40 },
      ],
    })
    expect(out).toHaveLength(1)
    expect(out[0].label).toBe('CPU 使用率')
    expect(out[0].points.map((p) => p.avg)).toEqual([10, 30])
  })

  it('多标签按 label 拆序列并使用调色板', () => {
    const defs: HistoryMetricDef[] = [{ metric: 'net.rx_bps', label: '接收', color: '#0891b2' }]
    const out = resolveHistorySeries(defs, {
      'net.rx_bps': [
        { ts: 60, label: 'eth0', avg: 100, max: 200 },
        { ts: 60, label: 'eth1', avg: 50, max: 60 },
        { ts: 120, label: 'eth0', avg: 150, max: 200 },
      ],
    })
    expect(out.map((s) => s.label)).toEqual(['接收 (eth0)', '接收 (eth1)'])
    expect(out[0].points.map((p) => p.avg)).toEqual([100, 150])
    expect(out[1].points.map((p) => p.avg)).toEqual([50])
    expect(out[0].color).not.toBe(out[1].color)
  })

  it('includeLabels 只保留指定标签，sumLabels 按时间戳求和', () => {
    const defs: HistoryMetricDef[] = [{ metric: 'net.rx_bps', label: '接收', color: '#0891b2' }]
    const out = resolveHistorySeries(
      defs,
      {
        'net.rx_bps': [
          { ts: 60, label: 'eth0', avg: 100, max: 200 },
          { ts: 60, label: 'eth1', avg: 50, max: 60 },
          { ts: 60, label: 'docker0', avg: 999, max: 999 },
          { ts: 120, label: 'eth0', avg: 10, max: 20 },
        ],
      },
      { includeLabels: ['eth0', 'eth1'], sumLabels: true },
    )
    expect(out).toHaveLength(1)
    expect(out[0].label).toBe('接收')
    expect(out[0].points.map((p) => p.avg)).toEqual([150, 10])
  })

  it('filterLabel 只保留该标签的点；没有点的指标不产生序列', () => {
    const defs: HistoryMetricDef[] = [
      { metric: 'cpu.usage', label: 'CPU', color: '#2563eb' },
      { metric: 'memory.used', label: '已用', color: '#16a34a' },
    ]
    const out = resolveHistorySeries(
      defs,
      {
        'net.rx_bps': [{ ts: 60, label: 'eth1', avg: 5, max: 5 }],
      },
      { filterLabel: 'eth1' },
    )
    expect(out).toEqual([])
    const out2 = resolveHistorySeries(
      [{ metric: 'net.rx_bps', label: '接收', color: '#0891b2' }],
      { 'net.rx_bps': [{ ts: 60, label: 'eth0', avg: 1, max: 1 }, { ts: 60, label: 'eth1', avg: 5, max: 5 }] },
      { filterLabel: 'eth1' },
    )
    expect(out2).toHaveLength(1)
    expect(out2[0].points.map((p) => p.avg)).toEqual([5])
  })
})

describe('placeholderHistoryChartSeries', () => {
  it('为每条基础定义输出标签、颜色相同且 x/y 为空的占位序列', () => {
    const defs: HistoryMetricDef[] = [
      { metric: 'disk.read_bps', label: '读', color: '#7c3aed' },
      { metric: 'disk.write_bps', label: '写', color: '#db2777' },
    ]
    expect(placeholderHistoryChartSeries(defs)).toEqual([
      { label: '读', color: '#7c3aed', x: [], y: [] },
      { label: '写', color: '#db2777', x: [], y: [] },
    ])
  })
})

describe('toHistoryChartSeries', () => {
  it('转为图表所需的时间戳与数值数组', () => {
    const defs: HistoryMetricDef[] = [{ metric: 'cpu.usage', label: 'CPU', color: '#2563eb' }]
    const series = resolveHistorySeries(defs, {
      'cpu.usage': [{ ts: 60, avg: 10, max: 20 }, { ts: 120, avg: 30, max: 40 }],
    })
    expect(toHistoryChartSeries(series)[0]).toEqual({ label: 'CPU', color: '#2563eb', x: [60, 120], y: [10, 30] })
  })
})

describe('useResmonHistory', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.useFakeTimers()
    vi.setSystemTime(1_700_000_000 * 1000)
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  it('实时档不发请求；切到历史档按范围查 from/to 并解析序列', async () => {
    mockedApi.getResmonHistory.mockResolvedValue([{ ts: 1_699_999_940, avg: 12.5, max: 20 }])
    const defs = ref<HistoryMetricDef[]>(CPU_DEFS)
    const range = ref<ResmonRangeKey>('live')
    const history = useResmonHistory(defs, range)
    expect(history.series.value).toEqual([])
    expect(mockedApi.getResmonHistory).not.toHaveBeenCalled()

    range.value = '1h'
    await flushPromises()
    expect(mockedApi.getResmonHistory).toHaveBeenCalledTimes(1)
    const [metric, from, to] = mockedApi.getResmonHistory.mock.calls[0]
    expect(metric).toBe('cpu.usage')
    expect(to).toBe(1_700_000_000)
    expect(from).toBe(1_700_000_000 - 3600)

    expect(history.series.value).toHaveLength(1)
    expect(history.series.value[0].points[0].avg).toBe(12.5)
  })

  it('切换范围时中止在途请求并忽略过期结果', async () => {
    const resolvers: Array<(pts: resmonApi.ResmonHistoryPoint[]) => void> = []
    mockedApi.getResmonHistory.mockImplementation((_m, _f, _t, signal) => {
      return new Promise((resolve, reject) => {
        signal?.addEventListener('abort', () => reject(new Error('aborted')))
        resolvers.push(resolve)
      })
    })
    const defs = ref<HistoryMetricDef[]>(CPU_DEFS)
    const range = ref<ResmonRangeKey>('1h')
    const history = useResmonHistory(defs, range)
    await flushPromises()
    expect(resolvers).toHaveLength(1)

    range.value = '24h'
    await flushPromises()
    expect(resolvers).toHaveLength(2)
    resolvers[1]([{ ts: 60, avg: 99, max: 99 }])
    await flushPromises()
    await nextTick()
    expect(history.series.value[0].points[0].avg).toBe(99)

    range.value = 'live'
    await flushPromises()
    expect(history.series.value).toEqual([])
  })

  it('切换范围时立即清空上一个范围的点，新查询失败也不残留旧数据', async () => {
    const rejecters: Array<(err: Error) => void> = []
    mockedApi.getResmonHistory.mockResolvedValueOnce([{ ts: 60, avg: 12.5, max: 20 }]).mockImplementationOnce(
      (_m, _f, _t, signal) =>
        new Promise((_resolve, reject) => {
          rejecters.push(reject)
          signal?.addEventListener('abort', () => reject(new Error('aborted')))
        }),
    )
    const defs = ref<HistoryMetricDef[]>(CPU_DEFS)
    const range = ref<ResmonRangeKey>('1h')
    const history = useResmonHistory(defs, range)
    await flushPromises()
    expect(history.series.value).toHaveLength(1)

    range.value = '6h'
    await flushPromises()
    // 新查询尚未返回时旧点已清空，不把 1 小时的数据显示在 6 小时档下。
    expect(history.series.value).toEqual([])
    rejecters[0]?.(new Error('网络错误'))
    await flushPromises()
    expect(history.error.value).toBe('网络错误')
    expect(history.series.value).toEqual([])
  })

  it('请求失败显示错误文案，成功后清空', async () => {
    mockedApi.getResmonHistory
      .mockRejectedValueOnce(new Error('网络错误'))
      .mockResolvedValueOnce([{ ts: 60, avg: 1, max: 1 }])
    const defs = ref<HistoryMetricDef[]>(CPU_DEFS)
    const range = ref<ResmonRangeKey>('1h')
    const history = useResmonHistory(defs, range)
    await flushPromises()
    expect(history.error.value).toBe('网络错误')

    range.value = '6h'
    await flushPromises()
    expect(history.error.value).toBe('')
    expect(history.series.value).toHaveLength(1)
  })
})
