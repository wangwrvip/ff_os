/**
 * 状态监控 API 封装：当前快照与历史聚合点。
 */
import { api } from './client'

/** 磁盘使用情况（容量与读写速率，字节/秒）。 */
export interface DiskUsage {
  device: string
  mount: string
  total: number
  used: number
  readBps: number
  writeBps: number
}

/** 网卡收发速率（字节/秒）。 */
export interface NetUsage {
  name: string
  rxBps: number
  txBps: number
}

/** 温度读数（摄氏度）。 */
export interface Temperature {
  name: string
  celsius: number
}

/** 单次采样的主机状态快照。 */
export interface Snapshot {
  ts: number
  cpuUsage: number
  load1: number
  load5: number
  load15: number
  memTotal: number
  memUsed: number
  memAvailable: number
  swapTotal: number
  swapUsed: number
  disks: DiskUsage[]
  networks: NetUsage[]
  temperatures: Temperature[]
  uptimeSec: number
  processCount: number
}

/** 历史分钟聚合点；label 区分同一指标下的不同网卡/挂载点/传感器。 */
export interface Point {
  ts: number
  label?: string
  avg: number
  max: number
}

/** 获取当前主机状态快照。 */
export async function getCurrentMetrics(): Promise<Snapshot> {
  return api<Snapshot>('GET', '/api/v1/metrics/current')
}

/** 按指标与时间范围（秒级 Unix 时间戳）查询历史聚合点。 */
export async function getMetricsHistory(metric: string, from: number, to: number): Promise<Point[]> {
  const query = new URLSearchParams({
    metric,
    from: String(from),
    to: String(to),
  })
  const resp = await api<{ points: Point[] }>('GET', `/api/v1/metrics/history?${query.toString()}`)
  return resp.points ?? []
}
