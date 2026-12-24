/**
 * 资源监视器的展示格式化、阈值与「合计」口径：全部是纯函数，供各面板共用，避免重复逻辑。
 * 字节与速率格式化复用状态监控 store 导出的 formatBytes。
 */
import { formatBytes } from '../../stores/metrics'
import type { Temperature } from '../../api/metrics'

/** 「无数据」占位符：首轮无基线、设备未跟踪、尚未加载时统一显示全角破折号。 */
export const NO_DATA = '—'

/**
 * 判断一张网卡是否计入网络「合计」。
 * Docker 网桥（docker0）、veth*、br-*、tailscale0 等虚拟接口的流量与物理网卡重复
 * （一次容器间流量同时出现在两张 veth 与网桥上），全部相加会把合计放大数倍，所以只累加物理网卡。
 * 参数：nic — 网卡对象，只需要 virtual 字段。
 * 返回：true 表示物理网卡，应计入合计；只有后端明确标记 virtual === true 才算虚拟，
 *       字段缺失（尚未带该字段的旧后端）或 false 都按物理网卡处理。
 */
export function isPhysicalNic(nic: { virtual?: boolean }): boolean {
  return nic.virtual !== true
}

/**
 * 运行时间显示为「X天 Y时 Z分」，天数为 0 时省略「天」。
 * 参数：seconds — 运行秒数（非负）。
 * 返回：如 93784 → "1天 2时 3分"，7380 → "2时 3分"。
 */
export function formatUptimeBrief(seconds: number): string {
  const total = Math.max(0, Math.floor(seconds))
  const days = Math.floor(total / 86400)
  const hours = Math.floor((total % 86400) / 3600)
  const minutes = Math.floor((total % 3600) / 60)
  const parts = [`${hours}时`, `${minutes}分`]
  if (days > 0) parts.unshift(`${days}天`)
  return parts.join(' ')
}

/**
 * 百分比文本，保留 1 位小数。
 * 参数：value — 百分比数值（0～100）。
 * 返回：如 23.456 → "23.5%"。
 */
export function formatPercent(value: number): string {
  return `${value.toFixed(1)}%`
}

/**
 * 速率文本：字节/秒，按 1024 进制换算并保留 1 位小数。
 * 参数：bytesPerSecond — 每秒字节数。
 * 返回：如 2048 → "2.0 KB/s"。
 */
export function formatRate(bytesPerSecond: number): string {
  return `${formatBytes(bytesPerSecond)}/s`
}

/**
 * 温度文本，保留 1 位小数并带单位。
 * 参数：celsius — 摄氏度。
 * 返回：如 42.5 → "42.5 °C"。
 */
export function formatCelsius(celsius: number): string {
  return `${celsius.toFixed(1)} °C`
}

/** 阈值着色的类名：空串表示正常。 */
export type ThresholdClass = '' | 'threshold-warn' | 'threshold-danger'

/**
 * 温度阈值类名：不低于 75°C 为危险色，不低于 65°C 为警告色（设计文档第 4 节）。
 * 参数：celsius — 摄氏度。
 * 返回：threshold-danger / threshold-warn / 空串。
 */
export function temperatureClass(celsius: number): ThresholdClass {
  if (celsius >= 75) return 'threshold-danger'
  if (celsius >= 65) return 'threshold-warn'
  return ''
}

/**
 * 磁盘繁忙阈值类名：不低于 90% 为危险色，不低于 70% 为警告色（设计文档第 4 节）。
 * 参数：busyPct — 繁忙百分比。
 * 返回：threshold-danger / threshold-warn / 空串。
 */
export function busyClass(busyPct: number): ThresholdClass {
  if (busyPct >= 90) return 'threshold-danger'
  if (busyPct >= 70) return 'threshold-warn'
  return ''
}

/**
 * 取一组温度读数中的最高值，用于概览卡片的「最高温度」。
 * 参数：temperatures — 传感器读数数组（可为空）。
 * 返回：最高摄氏度；没有传感器时为 null。
 */
export function maxCelsius(temperatures: Temperature[]): number | null {
  if (temperatures.length === 0) return null
  return Math.max(...temperatures.map((t) => t.celsius))
}

/** 进程状态字母到中文的映射（设计文档第 4 节）。 */
const PROCESS_STATE_TEXT: Record<string, string> = {
  R: '运行中',
  S: '睡眠',
  D: '不可中断睡眠',
  T: '已停止',
  Z: '僵尸',
  I: '空闲',
}

/**
 * 进程状态的中文文本。
 * 参数：state — 内核状态字母（R/S/D/T/Z/I）。
 * 返回：对应中文；未知状态原样返回。
 */
export function processStateText(state: string): string {
  return PROCESS_STATE_TEXT[state] ?? state
}
