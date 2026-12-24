<script setup lang="ts">
/**
 * 概览面板：系统 / CPU / 内存 / 网络 / 磁盘五张卡片 + 磁盘表。
 * 只接收一拍 detail（由主视图的 summary 轮询提供），自己不请求接口。
 * 规则：
 * - ratesValid 为 false 时速率与占比显示「—」而不是 0；容量、运行时间、温度不依赖基线，照常显示；
 * - 磁盘 tracked 为 false 时该行的读速、写速、繁忙显示「—」，磁盘卡片的速率只合计被跟踪的磁盘；
 * - 最高温度与磁盘繁忙按阈值变色。
 */
import { computed } from 'vue'
import type { ResmonDetail, ResmonDisk } from '../../api/resmon'
import { formatBytes } from '../../utils/format'
import {
  NO_DATA,
  busyClass,
  formatCelsius,
  formatPercent,
  formatRate,
  formatUptimeBrief,
  isPhysicalNic,
  maxCelsius,
  temperatureClass,
} from './resmonFormat'

const props = defineProps<{
  /** 最近一拍资源详情；尚未加载时为 null。 */
  detail: ResmonDetail | null
}>()

/** 是否已有有效基线（决定速率与占比能否显示）。 */
const valid = computed(() => props.detail?.ratesValid === true)

/** 数值求和（空数组为 0）。 */
function sum(values: number[]): number {
  return values.reduce((acc, v) => acc + v, 0)
}

/** 物理网卡：虚拟接口（docker0、veth 等）的流量与物理网卡重复，不计入合计。 */
const physicalNics = computed(() => (props.detail?.networks ?? []).filter(isPhysicalNic))
/** 物理网卡接收速率合计（字节/秒）。 */
const netReceiveTotal = computed(() => sum(physicalNics.value.map((n) => n.receive)))
/** 物理网卡发送速率合计（字节/秒）。 */
const netTransmitTotal = computed(() => sum(physicalNics.value.map((n) => n.transmit)))
/** 被跟踪磁盘的读速率合计（字节/秒）。 */
const diskReadTotal = computed(() =>
  sum((props.detail?.disks ?? []).filter((d) => d.tracked).map((d) => d.readBps)),
)
/** 被跟踪磁盘的写速率合计（字节/秒）。 */
const diskWriteTotal = computed(() =>
  sum((props.detail?.disks ?? []).filter((d) => d.tracked).map((d) => d.writeBps)),
)
/** 最高温度（摄氏度）；没有传感器时为 null。 */
const maxTemp = computed(() => maxCelsius(props.detail?.temperatures ?? []))

/** 内存已用百分比（容量之比，不依赖速率基线）。 */
const memoryPercent = computed(() => {
  const mem = props.detail?.mem
  if (!mem || mem.total <= 0) return NO_DATA
  return formatPercent((mem.used / mem.total) * 100)
})

/** 已用内存 / 总量文本。 */
const memoryText = computed(() => {
  const mem = props.detail?.mem
  return mem ? `${formatBytes(mem.used)} / ${formatBytes(mem.total)}` : NO_DATA
})

/** 磁盘容量单元格的已用百分比（决定进度条宽度）。 */
function diskUsedPercent(disk: ResmonDisk): number {
  if (disk.total <= 0) return 0
  return Math.min(100, (disk.used / disk.total) * 100)
}

/** 磁盘行速率文本：基线无效或设备未被跟踪时显示「—」。 */
function diskRate(bps: number, disk: ResmonDisk): string {
  return valid.value && disk.tracked ? formatRate(bps) : NO_DATA
}

/** 磁盘行繁忙文本：基线无效或设备未被跟踪时显示「—」。 */
function diskBusy(disk: ResmonDisk): string {
  return valid.value && disk.tracked ? formatPercent(disk.busyPct) : NO_DATA
}

/** 磁盘行繁忙阈值类名（只在能显示繁忙时才着色）。 */
function diskBusyClass(disk: ResmonDisk): string {
  return valid.value && disk.tracked ? busyClass(disk.busyPct) : ''
}

/** 网络合计速率文本：基线无效或一张物理网卡都没有时显示「—」，不退回去累加虚拟网卡。 */
function netRate(bps: number): string {
  return valid.value && physicalNics.value.length > 0 ? formatRate(bps) : NO_DATA
}
</script>

<template>
  <section class="resmon-panel" data-testid="panel-overview">
    <div v-if="!detail" class="loading-hint">加载中…</div>

    <div class="cards">
      <div class="metric-card">
        <div class="card-label">系统</div>
        <div class="card-value" data-testid="overview-hostname">{{ detail?.hostname || NO_DATA }}</div>
        <div class="card-sub">
          <span class="sub-label">运行时间</span>
          <span data-testid="overview-uptime">{{ detail ? formatUptimeBrief(detail.uptimeSec) : NO_DATA }}</span>
        </div>
      </div>
      <div class="metric-card">
        <div class="card-label">CPU</div>
        <div class="card-value" data-testid="overview-cpu-usage">{{
          valid ? formatPercent(detail?.cpuTimes.usage ?? 0) : NO_DATA
        }}</div>
        <div
          class="card-sub"
          :class="maxTemp === null ? '' : temperatureClass(maxTemp)"
          data-testid="overview-cpu-temp"
        >{{ maxTemp === null ? NO_DATA : formatCelsius(maxTemp) }}</div>
      </div>
      <div class="metric-card">
        <div class="card-label">内存（已用 / 总量）</div>
        <div class="card-value" data-testid="overview-memory">{{ memoryText }}</div>
        <div class="card-sub" data-testid="overview-memory-pct">{{ memoryPercent }}</div>
      </div>
      <div class="metric-card">
        <div class="card-label">负载（1 / 5 / 15 分钟）</div>
        <div class="card-value" data-testid="overview-load">{{
          detail ? `${detail.load1.toFixed(2)} / ${detail.load5.toFixed(2)} / ${detail.load15.toFixed(2)}` : NO_DATA
        }}</div>
      </div>
      <div class="metric-card">
        <div class="card-label">网络（物理网卡）</div>
        <div class="card-sub">
          <span class="sub-label">发送</span>
          <span data-testid="overview-net-transmit">{{ netRate(netTransmitTotal) }}</span>
        </div>
        <div class="card-sub">
          <span class="sub-label">接收</span>
          <span data-testid="overview-net-receive">{{ netRate(netReceiveTotal) }}</span>
        </div>
      </div>
      <div class="metric-card">
        <div class="card-label">磁盘</div>
        <div class="card-sub">
          <span class="sub-label">读</span>
          <span data-testid="overview-disk-read">{{ valid ? formatRate(diskReadTotal) : NO_DATA }}</span>
        </div>
        <div class="card-sub">
          <span class="sub-label">写</span>
          <span data-testid="overview-disk-write">{{ valid ? formatRate(diskWriteTotal) : NO_DATA }}</span>
        </div>
      </div>
    </div>

    <div v-if="detail" class="table-card">
      <h3>磁盘</h3>
      <table class="data-table" data-testid="overview-disk-table">
        <thead>
          <tr>
            <th>设备</th>
            <th>挂载点</th>
            <th>已用 / 容量</th>
            <th class="num">读速</th>
            <th class="num">写速</th>
            <th class="num">繁忙</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="disk in detail.disks" :key="disk.mount" data-testid="disk-row">
            <td data-testid="disk-device">{{ disk.device || NO_DATA }}</td>
            <td data-testid="disk-mount">{{ disk.mount }}</td>
            <td>
              <div class="bar" aria-hidden="true">
                <div class="bar-fill" :style="{ width: `${diskUsedPercent(disk)}%` }"></div>
              </div>
              <span data-testid="disk-capacity">{{ formatBytes(disk.used) }} / {{ formatBytes(disk.total) }}</span>
            </td>
            <td class="num" data-testid="disk-read">{{ diskRate(disk.readBps, disk) }}</td>
            <td class="num" data-testid="disk-write">{{ diskRate(disk.writeBps, disk) }}</td>
            <td class="num" :class="diskBusyClass(disk)" data-testid="disk-busy">{{ diskBusy(disk) }}</td>
          </tr>
          <tr v-if="detail.disks.length === 0">
            <td colspan="6" class="empty-hint">没有磁盘</td>
          </tr>
        </tbody>
      </table>
    </div>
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
  grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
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
.card-sub {
  display: flex;
  justify-content: space-between;
  gap: 8px;
  font-size: 12px;
  color: #334155;
}
.sub-label {
  color: #64748b;
}
.table-card {
  padding: 10px;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  background: #fff;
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
.bar {
  height: 4px;
  margin-bottom: 4px;
  border-radius: 2px;
  background: #e2e8f0;
  overflow: hidden;
}
.bar-fill {
  height: 100%;
  background: #2563eb;
}
.empty-hint {
  color: #94a3b8;
}
/* 阈值变色：警告（琥珀）、危险（红）。 */
.threshold-warn {
  color: #d97706;
  font-weight: 600;
}
.threshold-danger {
  color: #dc2626;
  font-weight: 600;
}
</style>
