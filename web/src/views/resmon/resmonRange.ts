/**
 * 资源管理器曲线范围定义：实时（3 秒轮询 60 点）与 1 小时 / 6 小时 / 24 小时 / 7 天历史档。
 * 各子标签共用同一组范围键与显示文字。
 */

/** 范围键：live 表示实时轮询曲线，其余为分钟聚合历史范围。 */
export type ResmonRangeKey = 'live' | '1h' | '6h' | '24h' | '7d'

/** 范围定义：key 为范围键，label 为按钮文字，seconds 为历史跨度秒数（live 为 0）。 */
export interface ResmonRangeDef {
  key: ResmonRangeKey
  label: string
  seconds: number
}

/** 全部范围（顺序即按钮显示顺序）。 */
export const RESMON_RANGES: ReadonlyArray<ResmonRangeDef> = [
  { key: 'live', label: '实时', seconds: 0 },
  { key: '1h', label: '1 小时', seconds: 3600 },
  { key: '6h', label: '6 小时', seconds: 6 * 3600 },
  { key: '24h', label: '24 小时', seconds: 24 * 3600 },
  { key: '7d', label: '7 天', seconds: 7 * 24 * 3600 },
]

/**
 * 取某个历史范围键对应的跨度秒数。
 * 参数：key — 范围键；live 或未知键返回 0。
 * 返回：秒数。
 */
export function rangeSeconds(key: ResmonRangeKey): number {
  return RESMON_RANGES.find((r) => r.key === key)?.seconds ?? 0
}
