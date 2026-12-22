<script setup lang="ts">
/**
 * 状态监控视图：
 * - 顶部概览卡片展示 CPU 使用率、内存、负载、运行时间与最高温度；
 * - 4 个 uPlot 折线图展示 CPU / 内存 / 网络 / 磁盘历史曲线，支持 1h/6h/24h/7d 范围切换；
 * - WebSocket 推送实时快照更新卡片，卸载时关闭连接并销毁图表。
 */
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import uPlot from 'uplot'
import 'uplot/dist/uPlot.min.css'
import { getCurrentMetrics, type Point } from '../api/metrics'
import { connectMetricsSocket, type MetricsSocketHandle } from '../api/ws'
import { formatBytes, useMetricsStore } from '../stores/metrics'
import { formatUptime } from '../utils/format'

const store = useMetricsStore()

/** 曲线时间范围键。 */
type RangeKey = '1h' | '6h' | '24h' | '7d'

/** 范围定义：秒数用于计算 from/to。 */
const ranges: Array<{ key: RangeKey; label: string; seconds: number }> = [
  { key: '1h', label: '1 小时', seconds: 3600 },
  { key: '6h', label: '6 小时', seconds: 6 * 3600 },
  { key: '24h', label: '24 小时', seconds: 24 * 3600 },
  { key: '7d', label: '7 天', seconds: 7 * 24 * 3600 },
]

/** 当前选中的时间范围。 */
const activeRange = ref<RangeKey>('1h')
/** 当前快照加载错误。 */
const currentError = ref('')
/** 历史加载错误。 */
const historyError = ref('')

/** 错误对象转可展示文本。 */
function errorText(err: unknown): string {
  if (err instanceof Error && err.message) return err.message
  return String(err)
}

// ---------- 概览卡片 ----------

/** CPU 使用率显示文本（取整百分比）。 */
const cpuDisplay = computed(() =>
  store.current ? `${Math.round(store.current.cpuUsage)}%` : '--',
)
/** 内存已用/总量显示。 */
const memoryDisplay = computed(() =>
  store.current
    ? `${formatBytes(store.current.memUsed)} / ${formatBytes(store.current.memTotal)}`
    : '--',
)
/** 1/5/15 分钟负载显示。 */
const loadDisplay = computed(() =>
  store.current
    ? `${store.current.load1.toFixed(2)} / ${store.current.load5.toFixed(2)} / ${store.current.load15.toFixed(2)}`
    : '--',
)
/** 运行时长显示。 */
const uptimeDisplay = computed(() =>
  store.current ? formatUptime(store.current.uptimeSec) : '--',
)
/** 最高温度显示；无传感器时显示 -。 */
const tempDisplay = computed(() => {
  const temps = store.current?.temperatures ?? []
  if (temps.length === 0) return '-'
  const max = Math.max(...temps.map((t) => t.celsius))
  return `${max.toFixed(1)} °C`
})

// ---------- 图表 ----------

/** 单个序列定义：指标名 + 默认标签 + 颜色。 */
interface ChartSeriesDef {
  metric: string
  label: string
  stroke: string
}

/** 单个图表定义：基础序列列表（多标签指标会按 label 自动拆分为多条曲线）。 */
interface ChartDef {
  key: 'cpu' | 'memory' | 'network' | 'disk'
  title: string
  series: ChartSeriesDef[]
}

/** 4 个折线图定义（顺序即页面展示顺序）。 */
const chartDefs: ChartDef[] = [
  {
    key: 'cpu',
    title: 'CPU 使用率 (%)',
    series: [{ metric: 'cpu.usage', label: 'CPU %', stroke: '#2563eb' }],
  },
  {
    key: 'memory',
    title: '内存使用（字节）',
    series: [
      { metric: 'memory.used', label: '已用', stroke: '#16a34a' },
      { metric: 'memory.total', label: '总量', stroke: '#94a3b8' },
    ],
  },
  {
    key: 'network',
    title: '网络吞吐（B/s）',
    series: [
      { metric: 'net.rx_bps', label: '接收', stroke: '#0891b2' },
      { metric: 'net.tx_bps', label: '发送', stroke: '#f59e0b' },
    ],
  },
  {
    key: 'disk',
    title: '磁盘吞吐（B/s）',
    series: [
      { metric: 'disk.read_bps', label: '读', stroke: '#7c3aed' },
      { metric: 'disk.write_bps', label: '写', stroke: '#db2777' },
    ],
  },
]

/** 多标签曲线配色（在基础颜色之外循环使用）。 */
const labelPalette = ['#0891b2', '#f59e0b', '#7c3aed', '#db2777', '#16a34a', '#dc2626', '#2563eb']

/** 解析后的曲线序列（带对应历史点）。 */
interface ResolvedSeries {
  label: string
  stroke: string
  points: Point[]
}

// 四个图表容器引用（显式声明便于模板与类型检查）。
const cpuChartEl = ref<HTMLDivElement | null>(null)
const memoryChartEl = ref<HTMLDivElement | null>(null)
const networkChartEl = ref<HTMLDivElement | null>(null)
const diskChartEl = ref<HTMLDivElement | null>(null)

/** 已创建的 uPlot 实例（按图表 key）。 */
const charts = new Map<string, uPlot>()
/** 每个图表当前序列签名，用于标签集合变化时重建图表。 */
const chartSignatures = new Map<string, string>()

/** 返回各图表 DOM 容器映射。 */
function chartElements(): Record<string, HTMLDivElement | null> {
  return {
    cpu: cpuChartEl.value,
    memory: memoryChartEl.value,
    network: networkChartEl.value,
    disk: diskChartEl.value,
  }
}

/**
 * 把图表定义解析为实际曲线：对同一指标按历史点 label 分组，
 * 有多个标签（如 eth0/lo、不同挂载点）时分别生成序列，避免同一时间戳互相覆盖。
 */
function resolveSeries(def: ChartDef): ResolvedSeries[] {
  const out: ResolvedSeries[] = []
  for (const base of def.series) {
    const points = store.history[base.metric] ?? []
    const labels = Array.from(new Set(points.map((p) => p.label ?? '').filter((label) => label !== ''))).sort()
    if (labels.length === 0) {
      out.push({ label: base.label, stroke: base.stroke, points })
      continue
    }
    labels.forEach((label, index) => {
      out.push({
        label: labels.length > 1 ? `${base.label} (${label})` : base.label,
        stroke: labels.length > 1 ? labelPalette[index % labelPalette.length] : base.stroke,
        points: points.filter((p) => (p.label ?? '') === label),
      })
    })
  }
  return out
}

/** 生成序列签名（用于判断是否需要重建 uPlot 实例）。 */
function seriesSignature(seriesList: ResolvedSeries[]): string {
  return seriesList.map((s) => s.label).join('|')
}

/** 按解析后的序列构造 uPlot 对齐数据（x 轴为所有序列时间戳的并集）。 */
function buildChartData(seriesList: ResolvedSeries[]): uPlot.AlignedData {
  const tsSet = new Set<number>()
  for (const series of seriesList) {
    for (const point of series.points) tsSet.add(point.ts)
  }
  const xs = Array.from(tsSet).sort((a, b) => a - b)
  const ys = seriesList.map((series) => {
    const byTs = new Map(series.points.map((p) => [p.ts, p.avg]))
    return xs.map((ts) => (byTs.has(ts) ? byTs.get(ts)! : null))
  })
  return [xs, ...ys] as unknown as uPlot.AlignedData
}

/** 创建或重建单个图表并写入当前数据。 */
function rebuildChart(def: ChartDef, el: HTMLDivElement, seriesList: ResolvedSeries[]): void {
  const options: uPlot.Options = {
    width: el.clientWidth || 480,
    height: 180,
    series: [
      { label: '时间' },
      ...seriesList.map((s) => ({ label: s.label, stroke: s.stroke, width: 2 })),
    ],
    axes: [
      { stroke: '#64748b', grid: { stroke: '#e2e8f0' } },
      { stroke: '#64748b', grid: { stroke: '#e2e8f0' } },
    ],
  }
  const chart = new uPlot(options, buildChartData(seriesList), el)
  charts.set(def.key, chart)
  chartSignatures.set(def.key, seriesSignature(seriesList))
}

/** 创建全部图表实例并立即填充当前历史数据。 */
function initCharts(): void {
  const elements = chartElements()
  for (const def of chartDefs) {
    const el = elements[def.key]
    if (!el) continue
    rebuildChart(def, el, resolveSeries(def))
  }
}

/** 把最新历史数据写入全部图表；序列集合变化时重建对应图表。 */
function updateCharts(): void {
  const elements = chartElements()
  for (const def of chartDefs) {
    const el = elements[def.key]
    if (!el) continue
    const seriesList = resolveSeries(def)
    const signature = seriesSignature(seriesList)
    const existing = charts.get(def.key)
    if (!existing || chartSignatures.get(def.key) !== signature) {
      existing?.destroy()
      rebuildChart(def, el, seriesList)
    } else {
      existing.setData(buildChartData(seriesList))
    }
  }
}

/** 销毁全部图表实例。 */
function destroyCharts(): void {
  for (const chart of charts.values()) chart.destroy()
  charts.clear()
  chartSignatures.clear()
}

// ---------- 数据加载 ----------

/** 加载当前选中范围内的全部图表指标历史。 */
async function loadHistories(): Promise<void> {
  historyError.value = ''
  const to = Math.floor(Date.now() / 1000)
  const range = ranges.find((r) => r.key === activeRange.value) ?? ranges[0]
  const from = to - range.seconds
  const metrics = Array.from(new Set(chartDefs.flatMap((def) => def.series.map((s) => s.metric))))
  try {
    await Promise.all(metrics.map((metric) => store.loadHistory(metric, { from, to })))
  } catch (err) {
    historyError.value = `加载历史数据失败：${errorText(err)}`
  }
}

/** 切换时间范围并重新加载历史。 */
function selectRange(key: RangeKey): void {
  activeRange.value = key
  void loadHistories()
}

// WebSocket 句柄（组件卸载时关闭）。
let socketHandle: MetricsSocketHandle | null = null

// 历史数据更新时刷新图表。
watch(
  () => store.history,
  () => updateCharts(),
  { deep: true },
)

onMounted(() => {
  initCharts()
  // 实时推送：WS 消息直接更新当前快照。
  socketHandle = connectMetricsSocket((snap) => store.applySnapshot(snap))
  // 初始快照。
  getCurrentMetrics()
    .then((snap) => store.applySnapshot(snap))
    .catch((err) => {
      currentError.value = `加载当前状态失败：${errorText(err)}`
    })
  void loadHistories()
})

onBeforeUnmount(() => {
  socketHandle?.close()
  socketHandle = null
  destroyCharts()
})
</script>

<template>
  <section class="metrics-view">
    <header class="metrics-header">
      <h2>状态监控</h2>
      <span v-if="!store.current && !currentError" class="loading-hint">加载中…</span>
    </header>

    <div v-if="currentError" class="panel-error">{{ currentError }}</div>

    <div class="cards">
      <div class="metric-card">
        <div class="card-label">CPU 使用率</div>
        <div class="card-value" data-testid="cpu-usage">{{ cpuDisplay }}</div>
      </div>
      <div class="metric-card">
        <div class="card-label">内存（已用 / 总量）</div>
        <div class="card-value" data-testid="memory-usage">{{ memoryDisplay }}</div>
      </div>
      <div class="metric-card">
        <div class="card-label">负载（1 / 5 / 15 分钟）</div>
        <div class="card-value" data-testid="load-avg">{{ loadDisplay }}</div>
      </div>
      <div class="metric-card">
        <div class="card-label">运行时间</div>
        <div class="card-value" data-testid="uptime">{{ uptimeDisplay }}</div>
      </div>
      <div class="metric-card">
        <div class="card-label">最高温度</div>
        <div class="card-value" data-testid="temperature">{{ tempDisplay }}</div>
      </div>
    </div>

    <div class="range-bar" role="group" aria-label="历史时间范围">
      <button
        v-for="r in ranges"
        :key="r.key"
        type="button"
        class="range-button"
        :class="{ active: activeRange === r.key }"
        :data-testid="`range-${r.key}`"
        @click="selectRange(r.key)"
      >
        {{ r.label }}
      </button>
    </div>

    <div v-if="historyError" class="panel-error">{{ historyError }}</div>

    <div class="charts-grid">
      <div class="chart-card">
        <h3>CPU 使用率 (%)</h3>
        <div ref="cpuChartEl" class="chart-host" data-testid="chart-cpu"></div>
      </div>
      <div class="chart-card">
        <h3>内存使用（字节）</h3>
        <div ref="memoryChartEl" class="chart-host" data-testid="chart-memory"></div>
      </div>
      <div class="chart-card">
        <h3>网络吞吐（B/s）</h3>
        <div ref="networkChartEl" class="chart-host" data-testid="chart-network"></div>
      </div>
      <div class="chart-card">
        <h3>磁盘吞吐（B/s）</h3>
        <div ref="diskChartEl" class="chart-host" data-testid="chart-disk"></div>
      </div>
    </div>
  </section>
</template>

<style scoped>
.metrics-view {
  display: flex;
  flex-direction: column;
  gap: 12px;
  height: 100%;
  padding: 16px;
  box-sizing: border-box;
  overflow: auto;
  color: #0f172a;
  font-family: system-ui, -apple-system, 'Segoe UI', sans-serif;
  font-size: 13px;
}
.metrics-header {
  display: flex;
  align-items: center;
  gap: 10px;
}
.metrics-header h2 {
  margin: 0;
  font-size: 16px;
}
.loading-hint {
  color: #64748b;
  font-size: 12px;
}
.cards {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(150px, 1fr));
  gap: 10px;
}
.metric-card {
  padding: 10px 12px;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  background: #f8fafc;
}
.card-label {
  color: #64748b;
  font-size: 11px;
  margin-bottom: 4px;
}
.card-value {
  font-size: 16px;
  font-weight: 600;
  word-break: break-word;
}
.range-bar {
  display: flex;
  gap: 6px;
}
.range-button {
  padding: 5px 12px;
  border: 1px solid #cbd5e1;
  border-radius: 6px;
  background: #fff;
  color: #475569;
  cursor: pointer;
  font-size: 12px;
}
.range-button.active {
  background: #eff6ff;
  border-color: #93c5fd;
  color: #1d4ed8;
  font-weight: 600;
}
.charts-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(320px, 1fr));
  gap: 12px;
}
.chart-card {
  padding: 10px;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  background: #fff;
}
.chart-card h3 {
  margin: 0 0 6px;
  font-size: 13px;
  color: #334155;
}
.chart-host {
  width: 100%;
  min-height: 180px;
}
.panel-error {
  padding: 8px 10px;
  border-radius: 6px;
  background: #fef2f2;
  color: #b91c1c;
  font-size: 12px;
}
</style>
