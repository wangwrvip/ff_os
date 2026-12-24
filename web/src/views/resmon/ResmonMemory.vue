<script setup lang="ts">
/**
 * 内存面板：曲线（已用 / 可用）、分段进度条（已用 / 缓存 / 空闲）、容量指标（总量、已用、可用、缓存、交换）。
 * 容量指标来自 /proc/meminfo 的绝对值，不依赖速率基线，ratesValid 为 false 时照常显示；
 * 曲线在 ratesValid 为 false 时不画新点（图例显示「—」），与其它面板的首轮表现一致。
 * 只接收一拍 detail（由主视图的 summary 轮询提供），自己不请求接口。
 */
import { computed } from 'vue'
import type { ResmonDetail } from '../../api/resmon'
import { formatBytes } from '../../stores/metrics'
import ResmonLineChart, { type ResmonChartFrame, type ResmonChartSeries } from './ResmonLineChart.vue'
import { NO_DATA, formatPercent } from './resmonFormat'

const props = defineProps<{
  /** 最近一拍资源详情；尚未加载时为 null。 */
  detail: ResmonDetail | null
}>()

/** 曲线的两条序列（顺序与 frame.values 一致）。 */
const MEM_SERIES: ResmonChartSeries[] = [
  { label: '已用', color: '#2563eb' },
  { label: '可用', color: '#16a34a' },
]

/** 当前内存数据。 */
const mem = computed(() => props.detail?.mem)

/** 是否已有有效基线；首轮无效时曲线先不画（图例显示「—」），与其它面板一致。 */
const valid = computed(() => props.detail?.ratesValid === true)

/** 当前拍的曲线数据（已用、可用，字节）；基线无效时 valid=false，由图表沿用上一个点或显示「—」。 */
const frame = computed<ResmonChartFrame | null>(() => {
  if (!mem.value) return null
  return {
    ts: Math.floor(Date.now() / 1000),
    values: valid.value ? [mem.value.used, mem.value.available] : [],
    valid: valid.value,
  }
})

/** 分段进度条的一段。 */
interface Segment {
  key: string
  label: string
  value: number
  color: string
}

/**
 * 分段进度条的三段，之和恒等于总量：
 * 已用 = total − available（后端口径）；缓存 = available 中可回收的部分；空闲 = available 减去缓存。
 */
const segments = computed<Segment[]>(() => {
  const m = mem.value
  if (!m) return []
  const cached = Math.min(m.cached, m.available)
  const free = Math.max(0, m.available - cached)
  return [
    { key: 'used', label: '已用', value: m.used, color: '#2563eb' },
    { key: 'cached', label: '缓存', value: cached, color: '#94a3b8' },
    { key: 'free', label: '空闲', value: free, color: '#e2e8f0' },
  ]
})

/** 某一段占总量的百分比（用于宽度与图例）。 */
function segmentPercent(seg: Segment): string {
  const m = mem.value
  if (!m || m.total <= 0) return formatPercent(0)
  return formatPercent((seg.value / m.total) * 100)
}

/** 字节文本；未加载时显示「—」。 */
function bytes(value: number | undefined): string {
  return value === undefined ? NO_DATA : formatBytes(value)
}

/** 交换已用 / 总量文本。 */
const swapText = computed(() => (mem.value ? `${formatBytes(mem.value.swapUsed)} / ${formatBytes(mem.value.swapTotal)}` : NO_DATA))
</script>

<template>
  <section class="resmon-panel" data-testid="panel-memory">
    <div v-if="!detail" class="loading-hint">加载中…</div>
    <template v-else>
      <div class="table-card">
        <h3>内存分布</h3>
        <div class="seg-bar" data-testid="memory-bar" role="img" aria-label="内存分布：已用、缓存、空闲">
          <div
            v-for="seg in segments"
            :key="seg.key"
            class="seg"
            :style="{ width: segmentPercent(seg), background: seg.color }"
          ></div>
        </div>
        <div class="seg-legend">
          <span v-for="seg in segments" :key="seg.key" class="seg-item">
            <i class="seg-swatch" :style="{ background: seg.color }"></i>{{ seg.label }} {{ bytes(seg.value) }}（{{ segmentPercent(seg) }}）
          </span>
        </div>
      </div>

      <div class="chart-card">
        <h3>内存使用（字节）</h3>
        <ResmonLineChart :series="MEM_SERIES" :frame="frame" :format-value="formatBytes" :format-axis="formatBytes" />
      </div>

      <div class="cards">
        <div class="metric-card">
          <div class="card-label">总量</div>
          <div class="card-value" data-testid="memory-total">{{ bytes(mem?.total) }}</div>
        </div>
        <div class="metric-card">
          <div class="card-label">已用</div>
          <div class="card-value" data-testid="memory-used">{{ bytes(mem?.used) }}</div>
        </div>
        <div class="metric-card">
          <div class="card-label">可用</div>
          <div class="card-value" data-testid="memory-available">{{ bytes(mem?.available) }}</div>
        </div>
        <div class="metric-card">
          <div class="card-label">缓存</div>
          <div class="card-value" data-testid="memory-cached">{{ bytes(mem?.cached) }}</div>
        </div>
        <div class="metric-card">
          <div class="card-label">交换（已用 / 总量）</div>
          <div class="card-value small" data-testid="memory-swap">{{ swapText }}</div>
        </div>
      </div>
    </template>
  </section>
</template>

<style scoped>
.resmon-panel {
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.loading-hint {
  color: #64748b;
  font-size: 12px;
}
.chart-card,
.table-card {
  padding: 10px;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  background: #fff;
}
.chart-card h3,
.table-card h3 {
  margin: 0 0 6px;
  font-size: 13px;
  color: #334155;
}
.seg-bar {
  display: flex;
  height: 10px;
  border-radius: 5px;
  background: #f1f5f9;
  overflow: hidden;
}
.seg-legend {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
  margin-top: 6px;
  color: #475569;
  font-size: 12px;
}
.seg-item {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}
.seg-swatch {
  width: 10px;
  height: 10px;
  border-radius: 2px;
}
.cards {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(150px, 1fr));
  gap: 10px;
}
.metric-card {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 10px 12px;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  background: #f8fafc;
}
.card-label {
  color: #64748b;
  font-size: 11px;
}
.card-value {
  font-size: 16px;
  font-weight: 600;
  word-break: break-word;
}
.card-value.small {
  font-size: 13px;
}
</style>
