<script setup lang="ts">
/**
 * CPU 面板：型号与拓扑、实时曲线（总使用率 / 用户 / 系统 / IO 等待）、时间分解 / 负载 / 温度指标。
 * ratesValid 为 false 时时间分解（含总使用率）显示「—」，曲线沿用上一个点；负载与温度不依赖基线，照常显示。
 * 曲线区支持「实时 / 1 小时 / 6 小时 / 24 小时 / 7 天」切换：实时用 summary 轮询的 60 点滑动曲线，
 * 历史档查询分钟聚合数据（指标 cpu.usage）。
 * 只接收一拍 detail（由主视图的 summary 轮询提供），自己不请求实时接口。
 */
import { computed, ref } from 'vue'
import type { ResmonDetail } from '../../api/resmon'
import ResmonLineChart, { type ResmonChartFrame, type ResmonChartSeries } from './ResmonLineChart.vue'
import ResmonRangeBar from './ResmonRangeBar.vue'
import { NO_DATA, formatCelsius, formatPercent, temperatureClass } from './resmonFormat'
import { placeholderHistoryChartSeries, toHistoryChartSeries, useResmonHistory, type HistoryMetricDef } from './useResmonHistory'
import type { ResmonRangeKey } from './resmonRange'

const props = defineProps<{
  /** 最近一拍资源详情；尚未加载时为 null。 */
  detail: ResmonDetail | null
}>()

/** 曲线的四条序列（顺序与 frame.values 一致）。 */
const CPU_SERIES: ResmonChartSeries[] = [
  { label: '总使用率', color: '#2563eb' },
  { label: '用户', color: '#16a34a' },
  { label: '系统', color: '#f59e0b' },
  { label: 'IO 等待', color: '#dc2626' },
]

/** 当前曲线范围：默认实时。 */
const range = ref<ResmonRangeKey>('live')
/** 历史曲线的基础定义（CPU 使用率单序列）。 */
const HISTORY_DEFS = computed<HistoryMetricDef[]>(() => [
  { metric: 'cpu.usage', label: 'CPU 使用率', color: '#2563eb' },
])
/** 历史曲线查询结果。 */
const history = useResmonHistory(HISTORY_DEFS, range)
/** 历史档传给图表的序列：无点时用基础定义的占位空序列，保持历史模式（空图 + 图例「—」）而不回退实时曲线。 */
const historySeries = computed(() => {
  if (range.value === 'live') return undefined
  const series = history.series.value
  // 有历史点时按解析结果绘制；无点（新装、加载中或失败）时用基础定义的占位空序列，保持历史模式。
  return series.length > 0 ? toHistoryChartSeries(series) : placeholderHistoryChartSeries(HISTORY_DEFS.value)
})

/** 是否已有有效基线（决定时间分解能否显示）。 */
const valid = computed(() => props.detail?.ratesValid === true)
/** 当前 CPU 时间分解。 */
const times = computed(() => props.detail?.cpuTimes)
/** 1 / 5 / 15 分钟负载文本。 */
const loads = computed(() =>
  props.detail
    ? `${props.detail.load1.toFixed(2)} / ${props.detail.load5.toFixed(2)} / ${props.detail.load15.toFixed(2)}`
    : NO_DATA,
)

/** 当前拍的曲线数据：基线无效时 valid=false，由图表沿用上一个点。 */
const frame = computed<ResmonChartFrame | null>(() => {
  if (!props.detail || !times.value) return null
  return {
    ts: Math.floor(Date.now() / 1000),
    values: valid.value ? [times.value.usage, times.value.user, times.value.system, times.value.iowait] : [],
    valid: valid.value,
  }
})

/** 时间分解各项的百分比文本；基线无效时显示「—」。 */
function pct(value: number | undefined): string {
  return valid.value && value !== undefined ? formatPercent(value) : NO_DATA
}
</script>

<template>
  <section class="resmon-panel" data-testid="panel-cpu">
    <div v-if="!detail" class="loading-hint">加载中…</div>
    <template v-else>
      <div class="cards">
        <div class="metric-card">
          <div class="card-label">型号</div>
          <div class="card-value small">{{ detail.cpu.model || NO_DATA }}</div>
        </div>
        <div class="metric-card">
          <div class="card-label">插槽 / 核心 / 线程</div>
          <div class="card-value small" data-testid="cpu-topology">{{
            `${detail.cpu.sockets} / ${detail.cpu.cores} / ${detail.cpu.threads}`
          }}</div>
        </div>
      </div>

      <div class="chart-card">
        <div class="chart-head">
          <h3>CPU 使用率 (%)</h3>
          <ResmonRangeBar v-model="range" />
        </div>
        <p v-if="history.error.value" class="panel-error" data-testid="history-error">{{ history.error.value }}</p>
        <ResmonLineChart
          :series="CPU_SERIES"
          :frame="frame"
          :history="historySeries"
          :y-max="100"
          :format-value="formatPercent"
        />
      </div>

      <div class="cards">
        <div class="metric-card">
          <div class="card-label">使用率</div>
          <div class="card-value" data-testid="cpu-usage">{{ pct(times?.usage) }}</div>
        </div>
        <div class="metric-card">
          <div class="card-label">用户</div>
          <div class="card-value" data-testid="cpu-user">{{ pct(times?.user) }}</div>
        </div>
        <div class="metric-card">
          <div class="card-label">系统</div>
          <div class="card-value" data-testid="cpu-system">{{ pct(times?.system) }}</div>
        </div>
        <div class="metric-card">
          <div class="card-label">IO 等待</div>
          <div class="card-value" data-testid="cpu-iowait">{{ pct(times?.iowait) }}</div>
        </div>
        <div class="metric-card">
          <div class="card-label">其他</div>
          <div class="card-value" data-testid="cpu-other">{{ pct(times?.other) }}</div>
        </div>
        <div class="metric-card">
          <div class="card-label">负载（1 / 5 / 15 分钟）</div>
          <div class="card-value" data-testid="cpu-load">{{ loads }}</div>
        </div>
      </div>

      <div class="table-card">
        <h3>温度</h3>
        <table v-if="detail.temperatures.length > 0" class="data-table" data-testid="cpu-temp-table">
          <thead>
            <tr>
              <th>传感器</th>
              <th class="num">温度</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="t in detail.temperatures" :key="t.name">
              <td>{{ t.name }}</td>
              <td class="num" :class="temperatureClass(t.celsius)">{{ formatCelsius(t.celsius) }}</td>
            </tr>
          </tbody>
        </table>
        <p v-else class="empty-hint">没有温度传感器</p>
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
.chart-card,
.table-card {
  padding: 10px;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  background: #fff;
}
/* 曲线标题与范围栏同一行、范围栏靠右，与内存/网络/磁盘面板一致。 */
.chart-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  flex-wrap: wrap;
  margin-bottom: 6px;
}
.chart-head h3 {
  margin: 0;
}
.panel-error {
  padding: 8px 10px;
  border-radius: 6px;
  background: #fef2f2;
  color: #b91c1c;
  font-size: 12px;
}
.chart-card h3,
.table-card h3 {
  margin: 0 0 6px;
  font-size: 13px;
  color: #334155;
}
.data-table {
  width: 100%;
  border-collapse: collapse;
}
.data-table th,
.data-table td {
  padding: 6px 8px;
  border-bottom: 1px solid #e2e8f0;
  text-align: left;
}
.data-table th {
  color: #64748b;
  font-size: 12px;
  font-weight: 500;
}
.data-table .num {
  text-align: right;
  font-variant-numeric: tabular-nums;
}
.empty-hint {
  margin: 0;
  color: #94a3b8;
  font-size: 12px;
}
.threshold-warn {
  color: #d97706;
  font-weight: 600;
}
.threshold-danger {
  color: #dc2626;
  font-weight: 600;
}
</style>
