/**
 * 状态监控前端 store：保存当前快照与按指标缓存的历史点。
 */
import { defineStore } from 'pinia'
import { getMetricsHistory, type Point, type Snapshot } from '../api/metrics'

/** 历史查询时间范围（Unix 秒）。 */
export interface TimeRange {
  from: number
  to: number
}

/**
 * 按 1024 进制格式化字节数为 B/KB/MB/GB/TB/PB，保留 1 位小数。
 */
export function formatBytes(n: number): string {
  if (!Number.isFinite(n) || n < 0) return '0.0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB']
  let value = n
  let index = 0
  while (value >= 1024 && index < units.length - 1) {
    value /= 1024
    index++
  }
  return `${value.toFixed(1)} ${units[index]}`
}

/** 状态监控全局 store。 */
export const useMetricsStore = defineStore('metrics', {
  state: () => ({
    /** 最近一次实时/当前快照。 */
    current: null as Snapshot | null,
    /** 按指标名缓存的历史点数组。 */
    history: {} as Record<string, Point[]>,
  }),
  getters: {
    /** 暴露格式化工具，便于模板与测试通过 store 访问。 */
    formatBytes: () => formatBytes,
  },
  actions: {
    /** 应用一份最新快照（来自 /metrics/current 或 WebSocket 推送）。 */
    applySnapshot(snap: Snapshot): void {
      this.current = snap
    },
    /**
     * 加载指定指标在时间范围内的历史聚合点并写入 history。
     * 出错时向调用方抛出异常，由视图层展示错误信息。
     */
    async loadHistory(metric: string, range: TimeRange): Promise<void> {
      const points = await getMetricsHistory(metric, range.from, range.to)
      this.history[metric] = points
    },
  },
})
