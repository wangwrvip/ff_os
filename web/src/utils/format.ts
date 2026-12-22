/**
 * 展示格式化工具：容量与运行时长。
 */

/**
 * 将字节数按 1024 进制格式化为 B/KB/MB/GB/TB/PB，保留 1 位小数。
 * 参数 bytes 为字节数；非法/负数返回 "0.0 B"。
 */
export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return '0.0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB']
  let value = bytes
  let index = 0
  while (value >= 1024 && index < units.length - 1) {
    value /= 1024
    index++
  }
  return `${value.toFixed(1)} ${units[index]}`
}

/**
 * 将秒数格式化为中文可读的运行时长（天/小时/分/秒，省略为 0 的高位单位）。
 * 参数 seconds 为非负秒数。
 */
export function formatUptime(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds < 0) return '0秒'
  let rest = Math.floor(seconds)
  const days = Math.floor(rest / 86400)
  rest %= 86400
  const hours = Math.floor(rest / 3600)
  rest %= 3600
  const minutes = Math.floor(rest / 60)
  const secs = rest % 60
  const parts: string[] = []
  if (days > 0) parts.push(`${days}天`)
  if (hours > 0) parts.push(`${hours}小时`)
  if (minutes > 0) parts.push(`${minutes}分`)
  parts.push(`${secs}秒`)
  return parts.join(' ')
}
