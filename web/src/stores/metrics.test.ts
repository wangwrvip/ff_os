import { describe, expect, it, vi, beforeEach } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useMetricsStore, formatBytes } from './metrics'
import * as metricsApi from '../api/metrics'

// 隔离历史查询接口。
vi.mock('../api/metrics', () => ({
  getCurrentMetrics: vi.fn(),
  getMetricsHistory: vi.fn(),
}))

const mockedApi = vi.mocked(metricsApi)

describe('metrics store', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  it('applySnapshot 更新 current', () => {
    const store = useMetricsStore()
    store.applySnapshot({
      ts: 1700000000,
      cpuUsage: 25,
      load1: 0.5,
      load5: 0.25,
      load15: 0.1,
      memTotal: 1024,
      memUsed: 512,
      memAvailable: 512,
      swapTotal: 0,
      swapUsed: 0,
      disks: [],
      networks: [],
      temperatures: [],
      uptimeSec: 10,
      processCount: 3,
    })
    expect(store.current?.cpuUsage).toBe(25)
    expect(store.current?.processCount).toBe(3)
  })

  it('loadHistory 调用接口并写入 history[metric]', async () => {
    const points = [
      { ts: 100, avg: 10, max: 20 },
      { ts: 160, avg: 30, max: 40 },
    ]
    mockedApi.getMetricsHistory.mockResolvedValue(points)
    const store = useMetricsStore()
    await store.loadHistory('cpu.usage', { from: 100, to: 200 })
    expect(mockedApi.getMetricsHistory).toHaveBeenCalledWith('cpu.usage', 100, 200)
    expect(store.history['cpu.usage']).toEqual(points)
  })

  it('formatBytes 按 1024 进制格式化', () => {
    expect(formatBytes(1536)).toBe('1.5 KB')
    expect(formatBytes(0)).toBe('0.0 B')
    expect(formatBytes(1024 * 1024)).toBe('1.0 MB')
  })
})
