<script lang="ts">
/**
 * 曲线数据窗口的纯函数：不依赖 uPlot 与 DOM，便于单元测试。
 */

/** 命名序列：图例文字与曲线颜色。 */
export interface ResmonChartSeries {
  label: string
  color: string
}

/** 一拍数据：values 与 series 一一对应；valid 为 false 时各序列沿用上一个点。 */
export interface ResmonChartFrame {
  /** 采样时间（Unix 秒），作为 x 轴。 */
  ts: number
  values: number[]
  valid: boolean
}

/** 曲线数据窗口：x 为时间戳（秒），ys 与 series 一一对应。 */
export interface ResmonChartWindow {
  x: number[]
  ys: number[][]
}

/** 窗口最多保留的点数：60 点 × 3 秒 ≈ 3 分钟。 */
export const RESMON_CHART_POINTS = 60

/**
 * 创建一个空窗口。
 * 参数：seriesCount — 序列条数（非负）。
 * 返回：x 为空、ys 为 seriesCount 个空数组的窗口。
 */
export function createChartWindow(seriesCount: number): ResmonChartWindow {
  return { x: [], ys: Array.from({ length: seriesCount }, () => []) }
}

/**
 * 向窗口追加一拍，返回新窗口（不修改入参）。
 * 参数：win — 当前窗口；frame — 这一拍；maxPoints — 窗口上限，默认 60。
 * 返回：追加后的窗口。
 * 注意：
 * - 无效帧或缺失的序列值沿用该序列的上一个点，使曲线连续；
 * - 窗口为空时忽略无效帧（没有可沿用的值，也不应画出错误的零值）；
 * - 超过 maxPoints 时丢弃最旧的点。
 */
export function appendChartFrame(
  win: ResmonChartWindow,
  frame: ResmonChartFrame,
  maxPoints: number = RESMON_CHART_POINTS,
): ResmonChartWindow {
  if (!frame.valid && win.x.length === 0) return win
  const ys = win.ys.map((series, i) => {
    const candidate = frame.valid ? frame.values[i] : undefined
    const value = typeof candidate === 'number' && Number.isFinite(candidate) ? candidate : series[series.length - 1]
    return [...series, value].slice(-maxPoints)
  })
  return { x: [...win.x, frame.ts].slice(-maxPoints), ys }
}
</script>

<script setup lang="ts">
/**
 * uPlot 实时曲线：接收命名序列与逐拍数据，内部维护 60 点滑动窗口。
 * 每次收到新帧就追加到窗口并 setData；组件卸载时销毁 uPlot 实例。
 * - y 轴刻度可用 formatAxis 格式化，轴宽按格式化后的文字实际测量，避免长文字被裁剪；
 * - 图例在鼠标未悬停时显示每条序列最新一个点（uPlot 自身只在悬停时刷新图例，所以每次 setData 后显式刷新），
 *   悬停时显示光标所在点，序列窗口为空时显示「—」。
 */
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import uPlot from 'uplot'
import 'uplot/dist/uPlot.min.css'
import { NO_DATA } from './resmonFormat'

const props = withDefaults(
  defineProps<{
    /** 曲线序列定义；在挂载时确定，挂载后不再变化（各面板都使用常量序列）。 */
    series: ResmonChartSeries[]
    /** 最新一拍；null 表示尚无数据。 */
    frame: ResmonChartFrame | null
    /** y 轴固定上限（如百分比图为 100）；不传则由 uPlot 自动确定范围。 */
    yMax?: number
    /** 图例（悬停点或最新点）的数值格式化，默认原样输出。 */
    formatValue?: (value: number) => string
    /** y 轴刻度文字格式化（如字节、速率）；不传则用 uPlot 默认的数值格式。 */
    formatAxis?: (value: number) => string
  }>(),
  { yMax: undefined, formatValue: (value: number) => String(value), formatAxis: undefined },
)

/** 图表高度（像素），与状态监控的图表一致。 */
const CHART_HEIGHT = 180
/** 刻度文字字体，与 uPlot 内置默认一致，用于测量轴宽。 */
const AXIS_FONT =
  '12px system-ui, -apple-system, "Segoe UI", Roboto, "Helvetica Neue", Arial, "Noto Sans", sans-serif'
/**
 * y 轴上刻度文字之外的空间：uPlot 的 axis.size 包含「刻度文字 + 文字与刻度线的间距 gap（默认 5）
 * + 刻度线 ticks（默认 10）」三部分，再加少量余量。
 */
const AXIS_PADDING = 5 + 10 + 5
/** 刻度文字尚未生成时使用的 y 轴宽度，与 uPlot 默认一致。 */
const DEFAULT_AXIS_SIZE = 50
/** 没有 canvas 可供测量时，每个字符的估算宽度（像素，12px 字体的数字与大写字母约 7px）。 */
const FALLBACK_CHAR_WIDTH = 7

/** 图表容器。 */
const host = ref<HTMLDivElement | null>(null)
/** 当前 uPlot 实例；未挂载或已销毁时为 null。 */
let chart: uPlot | null = null
/** 当前数据窗口。 */
let win: ResmonChartWindow = createChartWindow(props.series.length)
/** 惰性创建的测量用 2D 上下文；undefined 表示尚未创建，null 表示环境不支持 canvas。 */
let measureCtx: CanvasRenderingContext2D | null | undefined

/** 测量一段文字的像素宽度；环境不支持 canvas 时按字符数估算。 */
function textWidth(text: string): number {
  if (measureCtx === undefined) {
    measureCtx = null
    try {
      measureCtx = document.createElement('canvas').getContext('2d')
    } catch {
      measureCtx = null
    }
  }
  if (measureCtx) {
    measureCtx.font = AXIS_FONT
    return measureCtx.measureText(text).width
  }
  return text.length * FALLBACK_CHAR_WIDTH
}

/**
 * y 轴宽度：按格式化后的刻度文字实际宽度留出空间。
 * uPlot 默认把 y 轴宽度固定为 50px，字节原始值（如 16,000,000,000）会被左侧裁掉。
 * 参数：values — 当前刻度文字（已格式化；未传 formatAxis 时是 uPlot 默认的千分位数字字符串，
 *       类型上允许数字，所以统一转字符串再测量）；uPlot 首次计算尺寸时尚未生成刻度，传入 null。
 * 返回：最宽文字宽度加留白；没有文字时用默认宽度（uPlot 随后会带真实文字再算一轮直到收敛）。
 */
function yAxisSize(_self: uPlot, values: ReadonlyArray<string | number | null> | null): number {
  if (!values || values.length === 0) return DEFAULT_AXIS_SIZE
  let widest = 0
  for (const value of values) {
    if (value != null) widest = Math.max(widest, textWidth(String(value)))
  }
  return Math.ceil(widest) + AXIS_PADDING
}

/** 取一条序列最新的有效值（从末尾找第一个有限数值）；没有则返回 null。 */
function latestValue(values: ReadonlyArray<number | null | undefined> | undefined): number | null {
  if (!values) return null
  for (let i = values.length - 1; i >= 0; i--) {
    const v = values[i]
    if (typeof v === 'number' && Number.isFinite(v)) return v
  }
  return null
}

/**
 * 图例值：悬停时显示光标所在点（缺口点为「—」）；无悬停时显示该序列最新一个点；窗口为空为「—」。
 * uPlot 在无光标时会以 (self, null, sidx, null) 调用本函数，鼠标移出后也走这条路径。
 */
function legendValue(u: uPlot, rawValue: number | null, seriesIdx: number, idx: number | null): string {
  if (idx != null) return rawValue == null ? NO_DATA : props.formatValue(rawValue)
  const series = u.data[seriesIdx] as Array<number | null | undefined> | undefined
  const latest = latestValue(series)
  return latest == null ? NO_DATA : props.formatValue(latest)
}

/**
 * 把图例刷新到最新一个点（窗口为空时为「—」）。
 * uPlot 初始与 setData 后都不会在无悬停时刷新图例（保留初始的「--」），所以显式刷新；
 * 鼠标悬停中（cursor.idx 非 null）时不打扰，由 uPlot 自己维护光标处的值。
 */
function syncLegendToLatest(): void {
  if (!chart || chart.cursor.idx != null) return
  const lastIdx = win.x.length - 1
  chart.setLegend(lastIdx >= 0 ? { idx: lastIdx } : {})
}

/** 把窗口转成 uPlot 的对齐数据：[x, ...每条序列的 y]。 */
function alignedData(): uPlot.AlignedData {
  return [win.x, ...win.ys] as unknown as uPlot.AlignedData
}

/** 创建 uPlot 实例并写入当前窗口。 */
function createChart(): void {
  if (!host.value) return
  const formatAxis = props.formatAxis
  const yAxis: uPlot.Axis = { stroke: '#64748b', grid: { stroke: '#e2e8f0' }, size: yAxisSize }
  if (formatAxis) yAxis.values = (_self: uPlot, splits: number[]) => splits.map((v) => formatAxis(v))
  const options: uPlot.Options = {
    width: host.value.clientWidth || 480,
    height: CHART_HEIGHT,
    series: [
      { label: '时间' },
      ...props.series.map((s) => ({
        label: s.label,
        stroke: s.color,
        width: 2,
        value: legendValue,
      })),
    ],
    axes: [{ stroke: '#64748b', grid: { stroke: '#e2e8f0' } }, yAxis],
  }
  // 百分比图固定 0～100，避免低使用率时曲线贴底。
  if (props.yMax !== undefined) options.scales = { y: { range: [0, props.yMax] } }
  chart = new uPlot(options, alignedData(), host.value)
  syncLegendToLatest()
}

// 新帧到达：先入窗口（未挂载时只更新窗口），再写入图表并刷新图例。
watch(
  () => props.frame,
  (frame) => {
    if (!frame) return
    win = appendChartFrame(win, frame)
    if (!chart) return
    chart.setData(alignedData())
    syncLegendToLatest()
  },
  { immediate: true },
)

onMounted(createChart)

onBeforeUnmount(() => {
  chart?.destroy()
  chart = null
})
</script>

<template>
  <div ref="host" class="resmon-chart"></div>
</template>

<style scoped>
.resmon-chart {
  width: 100%;
  min-height: 180px;
}
</style>
