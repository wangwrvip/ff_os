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

/** 历史曲线的一条序列：历史档模式下使用（x 为时间戳，y 与 x 对齐，缺失为 null）。 */
export interface ResmonHistoryChartSeries {
  label: string
  color: string
  x: number[]
  y: Array<number | null>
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
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import uPlot from 'uplot'
import 'uplot/dist/uPlot.min.css'
import { NO_DATA } from './resmonFormat'

const props = withDefaults(
  defineProps<{
    /** 曲线序列定义；在挂载时确定，挂载后不再变化（各面板都使用常量序列）。 */
    series: ResmonChartSeries[]
    /** 最新一拍；null 表示尚无数据（实时档使用）。 */
    frame: ResmonChartFrame | null
    /** 历史序列；非空时以历史数据模式绘制（忽略 frame）。 */
    history?: ResmonHistoryChartSeries[]
    /** y 轴固定上限（如百分比图为 100）；不传则由 uPlot 自动确定范围。 */
    yMax?: number
    /** 图例（悬停点或最新点）的数值格式化，默认原样输出。 */
    formatValue?: (value: number) => string
    /** y 轴刻度文字格式化（如字节、速率）；不传则用 uPlot 默认的数值格式。 */
    formatAxis?: (value: number) => string
  }>(),
  { history: undefined, yMax: undefined, formatValue: (value: number) => String(value), formatAxis: undefined },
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
/** 当前数据窗口（历史模式下不维护）。 */
let win: ResmonChartWindow = createChartWindow(props.series.length)
/** 惰性创建的测量用 2D 上下文；undefined 表示尚未创建，null 表示环境不支持 canvas。 */
let measureCtx: CanvasRenderingContext2D | null | undefined
/** 当前图表实际绘制的序列标签签名；变化时需要重建图表。 */
let lastLabels = ''

/** 是否处于历史数据模式（有历史序列传入）。 */
const historyMode = computed(() => Array.isArray(props.history) && props.history.length > 0)

/** 历史模式下全部序列的 x 并集（升序）。 */
function historyUnionX(history: ResmonHistoryChartSeries[]): number[] {
  const set = new Set<number>()
  for (const s of history) for (const ts of s.x) set.add(ts)
  return Array.from(set).sort((a, b) => a - b)
}

/** 历史序列转成 uPlot 对齐数据。 */
function historyAlignedData(history: ResmonHistoryChartSeries[]): uPlot.AlignedData {
  const xs = historyUnionX(history)
  const ys = history.map((s) => {
    const byTs = new Map(s.x.map((ts, i) => [ts, s.y[i] ?? null]))
    return xs.map((ts) => (byTs.has(ts) ? byTs.get(ts)! : null))
  })
  return [xs, ...ys] as unknown as uPlot.AlignedData
}

/** 当前应绘制的序列定义（实时模式来自 props.series，历史模式来自 props.history）。 */
function activeSeries(): ResmonChartSeries[] {
  if (historyMode.value) {
    return (props.history ?? []).map((s) => ({ label: s.label, color: s.color }))
  }
  return props.series
}

/** 当前应绘制的对齐数据。 */
function activeData(): uPlot.AlignedData {
  if (historyMode.value) return historyAlignedData(props.history ?? [])
  return alignedData()
}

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
 * 参数：values — 当前刻度文字；uPlot 首次计算尺寸时尚未生成刻度，传入 null。
 * 返回：最宽文字宽度加留白；没有文字时用默认宽度。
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
 */
function legendValue(u: uPlot, rawValue: number | null, seriesIdx: number, idx: number | null): string {
  if (idx != null) return rawValue == null ? NO_DATA : props.formatValue(rawValue)
  const series = u.data[seriesIdx] as Array<number | null | undefined> | undefined
  const latest = latestValue(series)
  return latest == null ? NO_DATA : props.formatValue(latest)
}

/** 把图例刷新到最新一个点；鼠标悬停中不打扰。 */
function syncLegendToLatest(): void {
  if (!chart || chart.cursor.idx != null) return
  const xs = (chart.data[0] as number[] | undefined) ?? []
  const lastIdx = xs.length - 1
  chart.setLegend(lastIdx >= 0 ? { idx: lastIdx } : {})
}

/** 把窗口转成 uPlot 的对齐数据：[x, ...每条序列的 y]。 */
function alignedData(): uPlot.AlignedData {
  return [win.x, ...win.ys] as unknown as uPlot.AlignedData
}

/** 创建 uPlot 实例并写入当前数据。 */
function createChart(): void {
  if (!host.value) return
  const formatAxis = props.formatAxis
  const yAxis: uPlot.Axis = { stroke: '#64748b', grid: { stroke: '#e2e8f0' }, size: yAxisSize }
  if (formatAxis) yAxis.values = (_self: uPlot, splits: number[]) => splits.map((v) => formatAxis(v))
  const active = activeSeries()
  lastLabels = active.map((s) => s.label).join('|')
  const options: uPlot.Options = {
    width: host.value.clientWidth || 480,
    height: CHART_HEIGHT,
    series: [
      { label: '时间' },
      ...active.map((s) => ({
        label: s.label,
        stroke: s.color,
        width: 2,
        value: legendValue,
      })),
    ],
    axes: [{ stroke: '#64748b', grid: { stroke: '#e2e8f0' } }, yAxis],
  }
  if (props.yMax !== undefined) options.scales = { y: { range: [0, props.yMax] } }
  chart = new uPlot(options, activeData(), host.value)
  syncLegendToLatest()
}

/** 序列标签集合变化（切换实时/历史、历史多标签变化）时重建图表；否则只更新数据。 */
function refreshChart(): void {
  if (!chart) return
  const labels = activeSeries().map((s) => s.label).join('|')
  if (labels !== lastLabels) {
    chart.destroy()
    chart = null
    createChart()
    return
  }
  chart.setData(activeData())
  syncLegendToLatest()
}

// 新帧到达：先入窗口（未挂载时只更新窗口），再写入图表并刷新图例。
watch(
  () => props.frame,
  (frame) => {
    if (!frame || historyMode.value) return
    win = appendChartFrame(win, frame)
    if (!chart) return
    refreshChart()
  },
  { immediate: true },
)

// 历史数据变化：重建或刷新图表。
watch(
  () => props.history,
  () => {
    if (historyMode.value) {
      win = createChartWindow(props.series.length)
      refreshChart()
    } else if (chart) {
      // 回到实时档：重建窗口并用当前 frame 填上最新一点，避免等下一次轮询。
      win = createChartWindow(props.series.length)
      if (props.frame) win = appendChartFrame(win, props.frame)
      refreshChart()
    }
  },
  { deep: true },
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
