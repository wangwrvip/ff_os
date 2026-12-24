/**
 * 资源管理器历史数据钩子：按范围键查询一组指标在 [now - 秒数, now] 内的分钟聚合点，
 * 并把点解析为可绘制的序列（按 label 拆序列或跨 label 求和）。
 * 规则：
 * - 切换范围时中止在途请求并忽略过期结果；
 * - 实时（live）档不查询历史；调用方自行显示实时曲线；
 * - 拆序列：同一指标出现多个非空 label 时每条序列标成「基础名 (label)」，否则用基础名；
 * - 求和：sumLabels 为 true 时把满足标签过滤条件的各 label 数值按时间戳相加为一条序列。
 */
import { computed, ref, watch, type Ref, type ComputedRef } from 'vue'
import { getResmonHistory, type ResmonHistoryPoint } from '../../api/resmon'
import { rangeSeconds, type ResmonRangeKey } from './resmonRange'

/** 一条历史曲线的基础定义：指标名、默认标签与颜色。 */
export interface HistoryMetricDef {
  /** 后端历史指标名，如 cpu.usage、memory.used。 */
  metric: string
  /** 默认序列名。 */
  label: string
  /** 基础颜色（单序列时使用）。 */
  color: string
}

/** 解析后的可绘制序列：一个名字、颜色与该序列的历史点。 */
export interface HistorySeries {
  label: string
  color: string
  points: ResmonHistoryPoint[]
}

/** 历史曲线的查询与过滤选项。 */
export interface UseResmonHistoryOptions {
  /** 只保留 label 在列表内的点；null 表示不按 label 过滤。 */
  includeLabels?: ComputedRef<string[] | null>
  /** 只保留 label 等于该值的点；null 表示不过滤。 */
  filterLabel?: ComputedRef<string | null>
  /** 为 true 时把过滤后的各 label 数值按 ts 求和为一条序列；默认按 label 拆序列。可传 ComputedRef 随选择变化。 */
  sumLabels?: boolean | ComputedRef<boolean>
}

/** 同一指标下多标签拆序列时使用的配色（与状态监控原配色一致）。 */
const LABEL_PALETTE = ['#0891b2', '#f59e0b', '#7c3aed', '#db2777', '#16a34a', '#dc2626', '#2563eb']

/**
 * 把查询到的历史点解析为序列（纯函数，便于单元测试）。
 * 参数：defs — 基础曲线定义；pointsByMetric — 每个指标的历史点；options — 标签过滤与求和设置。
 * 返回：解析后的序列列表；没有点的指标不产生序列。
 */
export function resolveHistorySeries(
  defs: ReadonlyArray<HistoryMetricDef>,
  pointsByMetric: Record<string, ResmonHistoryPoint[]>,
  options: {
    includeLabels?: ReadonlyArray<string> | null
    filterLabel?: string | null
    sumLabels?: boolean
  } = {},
): HistorySeries[] {
  const out: HistorySeries[] = []
  for (const def of defs) {
    let points = pointsByMetric[def.metric] ?? []
    if (options.includeLabels) {
      const allowed = new Set(options.includeLabels)
      points = points.filter((p) => allowed.has(p.label ?? ''))
    }
    if (options.filterLabel) {
      points = points.filter((p) => (p.label ?? '') === options.filterLabel)
    }
    if (points.length === 0) continue
    if (options.sumLabels) {
      // 按时间戳累加各 label 的值；缺失的时间戳不补点。
      const byTs = new Map<number, number>()
      for (const p of points) byTs.set(p.ts, (byTs.get(p.ts) ?? 0) + p.avg)
      out.push({
        label: def.label,
        color: def.color,
        points: Array.from(byTs.entries())
          .sort((a, b) => a[0] - b[0])
          .map(([ts, avg]) => ({ ts, avg, max: avg })),
      })
      continue
    }
    const labels = Array.from(new Set(points.map((p) => p.label ?? '').filter((l) => l !== ''))).sort()
    if (labels.length === 0) {
      out.push({ label: def.label, color: def.color, points })
      continue
    }
    if (labels.length === 1) {
      out.push({ label: def.label, color: def.color, points })
      continue
    }
    labels.forEach((label, index) => {
      out.push({
        label: `${def.label} (${label})`,
        color: LABEL_PALETTE[index % LABEL_PALETTE.length],
        points: points.filter((p) => (p.label ?? '') === label),
      })
    })
  }
  return out
}

/**
 * 查询并解析历史序列。
 * 参数：defs — 基础曲线定义；rangeKey — 范围键；options — 标签过滤与求和设置。
 * 返回：series（解析后的序列）、error（最近一次查询错误文案，成功清空）、loading（是否在查询）。
 * 注意：rangeKey 为 live 时不发请求、series 为空；切换范围会中止上一次请求。
 */
export function useResmonHistory(
  defs: Ref<HistoryMetricDef[]>,
  rangeKey: Ref<ResmonRangeKey>,
  options: UseResmonHistoryOptions = {},
): { series: Ref<HistorySeries[]>; error: Ref<string>; loading: Ref<boolean> } {
  const pointsByMetric = ref<Record<string, ResmonHistoryPoint[]>>({})
  const error = ref('')
  const loading = ref(false)
  let requestId = 0
  let inFlight: AbortController | null = null

  /** 取当前时刻的秒级时间戳；独立函数便于测试替换 Date.now。 */
  function nowSeconds(): number {
    return Math.floor(Date.now() / 1000)
  }

  /** 查询当前范围的各指标历史。 */
  async function load(): Promise<void> {
    inFlight?.abort()
    inFlight = null
    if (rangeKey.value === 'live') {
      pointsByMetric.value = {}
      error.value = ''
      loading.value = false
      return
    }
    const id = ++requestId
    const ctrl = new AbortController()
    inFlight = ctrl
    loading.value = true
    error.value = ''
    // 新查询开始即清空旧点：切换范围或查询失败时不残留上一个范围/上一次的数据。
    pointsByMetric.value = {}
    const seconds = rangeSeconds(rangeKey.value)
    const to = nowSeconds()
    const from = to - seconds
    const metrics = Array.from(new Set(defs.value.map((d) => d.metric)))
    try {
      const results = await Promise.all(
        metrics.map((metric) => getResmonHistory(metric, from, to, ctrl.signal)),
      )
      if (id !== requestId) return
      const next: Record<string, ResmonHistoryPoint[]> = {}
      metrics.forEach((metric, index) => {
        next[metric] = results[index]
      })
      pointsByMetric.value = next
    } catch (err) {
      if (id !== requestId || ctrl.signal.aborted) return
      error.value = err instanceof Error && err.message ? err.message : String(err)
    } finally {
      if (id === requestId) loading.value = false
    }
  }

  watch(rangeKey, () => void load(), { immediate: true })
  watch(
    defs,
    () => {
      if (rangeKey.value !== 'live') void load()
    },
    { deep: true },
  )

  const series = computed<HistorySeries[]>(() => {
    if (rangeKey.value === 'live') return []
    return resolveHistorySeries(defs.value, pointsByMetric.value, {
      includeLabels: options.includeLabels?.value ?? null,
      filterLabel: options.filterLabel?.value ?? null,
      sumLabels: typeof options.sumLabels === 'boolean' ? options.sumLabels : options.sumLabels?.value ?? false,
    })
  })

  return { series, error, loading }
}

/**
 * 为历史曲线的每条基础定义生成无点的占位序列。
 * 用途：历史档查询未返回任何点（新装实例尚无历史、加载中或查询失败）时，图表仍以历史模式绘制空图，
 * 图例显示「—」，而不回退显示 3 秒轮询的实时曲线（否则选中「1 小时」等档位时看到的却是实时数据）。
 * 参数：defs — 基础曲线定义。
 * 返回：与 defs 一一对应的空序列（x 与 y 均为空数组）。
 */
export function placeholderHistoryChartSeries(defs: ReadonlyArray<HistoryMetricDef>): HistoryChartSeries[] {
  return defs.map((d) => ({ label: d.label, color: d.color, x: [], y: [] }))
}

/** 历史曲线传给图表组件的数据形状（与 ResmonLineChart 的 ResmonHistoryChartSeries 结构一致）。 */
export interface HistoryChartSeries {
  label: string
  color: string
  x: number[]
  y: Array<number | null>
}

/**
 * 把解析后的历史序列转为图表组件所需的对齐形状。
 * 参数：series — resolveHistorySeries 的结果。
 * 返回：x 为该序列时间戳、y 为对应 avg 的图表序列。
 */
export function toHistoryChartSeries(series: HistorySeries[]): HistoryChartSeries[] {
  return series.map((s) => ({
    label: s.label,
    color: s.color,
    x: s.points.map((p) => p.ts),
    y: s.points.map((p) => p.avg),
  }))
}
