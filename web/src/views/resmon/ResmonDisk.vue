<script setup lang="ts">
/**
 * 磁盘面板：每块磁盘的当前读写速率与繁忙明细 + 磁盘读写历史曲线。
 * - 曲线区支持「实时 / 1 小时 / 6 小时 / 24 小时 / 7 天」切换：实时用 60 点滑动曲线（合计所有被跟踪磁盘），
 *   历史档查询分钟聚合（disk.read_bps / disk.write_bps，按设备 label 累加）；
 * - ratesValid 为 false 时速率与繁忙显示「—」；tracked 为 false 的磁盘速率显示「—」；
 * - 概览页保留磁盘容量表，本页放当前速率/繁忙明细与历史曲线，避免重复。
 * 只接收一拍 detail（由主视图的 summary 轮询提供），不请求实时接口。
 */
import { computed, ref } from 'vue'
import type { ResmonDetail, ResmonDisk } from '../../api/resmon'
import { formatBytes } from '../../utils/format'
import ResmonLineChart, { type ResmonChartFrame, type ResmonChartSeries } from './ResmonLineChart.vue'
import ResmonRangeBar from './ResmonRangeBar.vue'
import { NO_DATA, busyClass, formatPercent, formatRate } from './resmonFormat'
import { placeholderHistoryChartSeries, toHistoryChartSeries, useResmonHistory, type HistoryMetricDef } from './useResmonHistory'
import type { ResmonRangeKey } from './resmonRange'

const props = defineProps<{
  /** 最近一拍资源详情；尚未加载时为 null。 */
  detail: ResmonDetail | null
}>()

/** 是否已有有效基线（决定速率与繁忙能否显示）。 */
const valid = computed(() => props.detail?.ratesValid === true)

/** 当前曲线范围：默认实时。 */
const range = ref<ResmonRangeKey>('live')

/** 曲线序列：读、写。 */
const DISK_SERIES: ResmonChartSeries[] = [
  { label: '读', color: '#7c3aed' },
  { label: '写', color: '#db2777' },
]

/** 被跟踪的磁盘（能在 diskstats 中算出速率的挂载点）。 */
const trackedDisks = computed(() => (props.detail?.disks ?? []).filter((d) => d.tracked))

/** 所有被跟踪磁盘的读速合计（字节/秒）。 */
const readTotal = computed(() => trackedDisks.value.reduce((acc, d) => acc + d.readBps, 0))
/** 所有被跟踪磁盘的写速合计（字节/秒）。 */
const writeTotal = computed(() => trackedDisks.value.reduce((acc, d) => acc + d.writeBps, 0))

/** 实时曲线帧：基线无效时 valid=false（沿用上一个点）。 */
const frame = computed<ResmonChartFrame | null>(() => {
  if (!props.detail) return null
  return {
    ts: Math.floor(Date.now() / 1000),
    values: valid.value ? [readTotal.value, writeTotal.value] : [],
    valid: valid.value,
  }
})

/** 历史曲线的基础定义：读、写。 */
const HISTORY_DEFS = computed<HistoryMetricDef[]>(() => [
  { metric: 'disk.read_bps', label: '读', color: '#7c3aed' },
  { metric: 'disk.write_bps', label: '写', color: '#db2777' },
])
/** 历史查询选项：按设备 label 累加（多个挂载点共用同一设备时按设备归并）。 */
const history = useResmonHistory(HISTORY_DEFS, range, {
  includeLabels: computed(() => trackedDisks.value.map((d) => d.device)),
  sumLabels: true,
})
/** 历史档传给图表的序列：无点时用基础定义的占位空序列，保持历史模式（空图 + 图例「—」）而不回退实时曲线。 */
const historySeries = computed(() => {
  if (range.value === 'live') return undefined
  const series = history.series.value
  // 有历史点时按解析结果绘制；无点（新装、加载中或失败）时用基础定义的占位空序列，保持历史模式。
  return series.length > 0 ? toHistoryChartSeries(series) : placeholderHistoryChartSeries(HISTORY_DEFS.value)
})

/** 磁盘行的速率文本：基线无效或设备未被跟踪时显示「—」。 */
function diskRate(bps: number, disk: ResmonDisk): string {
  return valid.value && disk.tracked ? formatRate(bps) : NO_DATA
}

/** 磁盘行的繁忙文本：基线无效或设备未被跟踪时显示「—」。 */
function diskBusy(disk: ResmonDisk): string {
  return valid.value && disk.tracked ? formatPercent(disk.busyPct) : NO_DATA
}

/** 磁盘行繁忙阈值类名。 */
function busyThreshold(disk: ResmonDisk): string {
  return valid.value && disk.tracked ? busyClass(disk.busyPct) : ''
}
</script>

<template>
  <section class="resmon-panel" data-testid="panel-disk">
    <div v-if="!detail" class="loading-hint">加载中…</div>
    <template v-else>
      <div class="chart-card">
        <div class="chart-head">
          <h3>磁盘读写（字节/秒）</h3>
          <ResmonRangeBar v-model="range" />
        </div>
        <p v-if="history.error.value" class="panel-error" data-testid="history-error">{{ history.error.value }}</p>
        <ResmonLineChart
          :series="DISK_SERIES"
          :frame="frame"
          :history="historySeries"
          :format-value="formatRate"
          :format-axis="formatRate"
        />
      </div>

      <div class="table-card">
        <h3>磁盘速率明细</h3>
        <table class="data-table" data-testid="disk-detail-table">
          <thead>
            <tr>
              <th>设备</th>
              <th>挂载点</th>
              <th class="num">已用 / 容量</th>
              <th class="num">读速</th>
              <th class="num">写速</th>
              <th class="num">繁忙</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="disk in detail.disks" :key="disk.mount" data-testid="disk-detail-row">
              <td data-testid="disk-detail-device">{{ disk.device || NO_DATA }}</td>
              <td data-testid="disk-detail-mount">{{ disk.mount }}</td>
              <td class="num" data-testid="disk-detail-capacity">{{ formatBytes(disk.used) }} / {{ formatBytes(disk.total) }}</td>
              <td class="num" data-testid="disk-detail-read">{{ diskRate(disk.readBps, disk) }}</td>
              <td class="num" data-testid="disk-detail-write">{{ diskRate(disk.writeBps, disk) }}</td>
              <td class="num" :class="busyThreshold(disk)" data-testid="disk-detail-busy">{{ diskBusy(disk) }}</td>
            </tr>
            <tr v-if="detail.disks.length === 0">
              <td colspan="6" class="empty-hint">没有磁盘</td>
            </tr>
          </tbody>
        </table>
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
  font-size: 13px;
  color: #334155;
}
.panel-error {
  padding: 8px 10px;
  border-radius: 6px;
  background: #fef2f2;
  color: #b91c1c;
  font-size: 12px;
}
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
  white-space: nowrap;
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
  color: #94a3b8;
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
