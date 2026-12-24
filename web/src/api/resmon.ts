/**
 * 资源管理器 API 封装：实时资源详情、进程列表与分钟聚合历史。
 * 字段与后端 internal/metrics/detail.go 的 JSON 形状一一对应（camelCase）。
 */
import { api } from './client'

/** 温度传感器读数（摄氏度）。 */
export interface Temperature {
  name: string
  celsius: number
}

/** CPU 静态信息（首次采样后不变）。 */
export interface ResmonCpuInfo {
  /** 型号名称，取不到时为空串。 */
  model: string
  /** 插槽数（physical id 去重后的个数，取不到为 0）。 */
  sockets: number
  /** 物理核心数（ARM 上取不到时等于 threads）。 */
  cores: number
  /** 逻辑线程数（processor 条目数）。 */
  threads: number
}

/** CPU 时间分解，各项均为占全机 CPU 能力的百分比（0～100）。 */
export interface ResmonCpuTimes {
  /** 总使用率 = user + system + iowait + other。 */
  usage: number
  /** 用户态（含 nice）。 */
  user: number
  /** 内核态（含 irq、softirq）。 */
  system: number
  /** 等待 IO。 */
  iowait: number
  /** 被虚拟化偷走的时间（steal）。 */
  other: number
}

/** 内存用量（字节）。 */
export interface ResmonMemory {
  total: number
  /** 已用 = total − available。 */
  used: number
  free: number
  available: number
  /** 缓存 = Cached + SReclaimable。 */
  cached: number
  buffers: number
  swapTotal: number
  swapUsed: number
  swapFree: number
}

/** 单个磁盘（挂载点）：容量与读写速率（字节/秒）、繁忙百分比。 */
export interface ResmonDisk {
  device: string
  mount: string
  total: number
  used: number
  /** 读写速率；tracked 为 false 时恒为 0，应显示「—」。 */
  readBps: number
  writeBps: number
  /** 繁忙百分比（io_ticks 差分 / 时间差）；tracked 为 false 时恒为 0。 */
  busyPct: number
  /** 设备是否能在 /proc/diskstats 中找到（LVM、加密卷等为 false）。 */
  tracked: boolean
}

/** 单张网卡：收发速率（字节/秒）与累计字节数。 */
export interface ResmonNic {
  name: string
  receive: number
  transmit: number
  rxBytes: number
  txBytes: number
  /**
   * 是否为虚拟接口（/sys/class/net/<name>/device 不存在，如 docker0、veth*、br-*、tailscale0）。
   * 虚拟接口的流量与物理网卡重复，前端只把 virtual === false 的网卡计入「合计」；
   * 旧后端不带该字段时按物理网卡处理。
   */
  virtual: boolean
}

/** 实时资源详情（GET /api/v1/resmon/summary）。 */
export interface ResmonDetail {
  hostname: string
  uptimeSec: number
  /** false 表示这是首次采样或距上次超过 30 秒，速率与占比尚无基线，应显示「—」。 */
  ratesValid: boolean
  cpu: ResmonCpuInfo
  cpuTimes: ResmonCpuTimes
  load1: number
  load5: number
  load15: number
  mem: ResmonMemory
  disks: ResmonDisk[]
  networks: ResmonNic[]
  temperatures: Temperature[]
}

/** 单个进程。 */
export interface ResmonProcess {
  pid: number
  /** 进程名（只取 comm，不含命令行参数）。 */
  name: string
  user: string
  /** 内核状态字母：R/S/D/T/Z/I，其余原样。 */
  state: string
  /** 占全机 CPU 能力的百分比；valid 为 false 时应显示「—」。 */
  cpu: number
  /** 常驻内存（字节）。 */
  memory: number
  readBps: number
  writeBps: number
}

/** 进程列表（GET /api/v1/resmon/processes）。 */
export interface ResmonProcessList {
  /** 含义与 ResmonDetail.ratesValid 相同。 */
  valid: boolean
  processes: ResmonProcess[]
}

/** 获取实时资源详情；signal 用于调用方停止轮询时中止请求。 */
export async function getResmonSummary(signal?: AbortSignal): Promise<ResmonDetail> {
  return api<ResmonDetail>('GET', '/api/v1/resmon/summary', undefined, { signal })
}

/** 获取进程列表（仅管理员）；signal 用于调用方停止轮询时中止请求。 */
export async function getResmonProcesses(signal?: AbortSignal): Promise<ResmonProcessList> {
  return api<ResmonProcessList>('GET', '/api/v1/resmon/processes', undefined, { signal })
}

/** 分钟聚合历史点；label 区分同一指标下的不同网卡/挂载点/设备。 */
export interface ResmonHistoryPoint {
  ts: number
  label?: string
  avg: number
  max: number
}

/**
 * 查询指定指标的历史聚合点。
 * 参数：metric — 历史指标名（如 cpu.usage、memory.used）；from、to — 秒级 Unix 时间戳。
 * 返回：按 ts 升序的聚合点；请求失败时抛出 ApiError。
 * 注意：历史表沿用 metrics_history，指标名与后端 internal/metrics/history.go 一致。
 */
export async function getResmonHistory(
  metric: string,
  from: number,
  to: number,
  signal?: AbortSignal,
): Promise<ResmonHistoryPoint[]> {
  const query = new URLSearchParams({ metric, from: String(from), to: String(to) })
  const resp = await api<{ points: ResmonHistoryPoint[] }>(
    'GET',
    `/api/v1/resmon/history?${query.toString()}`,
    undefined,
    { signal },
  )
  return resp.points ?? []
}
