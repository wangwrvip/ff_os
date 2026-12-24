<script setup lang="ts">
/**
 * 网络面板：每张网卡一张卡片（接收 / 发送速率），点击卡片选择曲线显示的对象：
 * 全部合计，或选中的一张网卡。
 * - 「全部合计」只累加物理网卡：docker0、veth*、br-*、tailscale0 等虚拟接口的流量与物理网卡重复，
 *   加进去会把合计放大数倍；一张物理网卡都没有时合计显示「—」。
 * - 虚拟网卡仍各自显示卡片（标注「虚拟」，排在物理网卡之后），可单独查看。
 * - ratesValid 为 false 时速率显示「—」，曲线沿用上一个点。
 * 曲线区支持「实时 / 1 小时 / 6 小时 / 24 小时 / 7 天」切换：实时用 60 点滑动曲线，
 * 历史档查询分钟聚合（net.rx_bps / net.tx_bps，选定单网卡时按 label 过滤，全部合计时只累加物理网卡）。
 * 只接收一拍 detail（由主视图的 summary 轮询提供），自己不请求实时接口。
 */
import { computed, ref, watch } from 'vue'
import type { ResmonDetail } from '../../api/resmon'
import ResmonLineChart, { type ResmonChartFrame, type ResmonChartSeries } from './ResmonLineChart.vue'
import ResmonRangeBar from './ResmonRangeBar.vue'
import { NO_DATA, formatRate, isPhysicalNic } from './resmonFormat'
import { placeholderHistoryChartSeries, toHistoryChartSeries, useResmonHistory, type HistoryMetricDef } from './useResmonHistory'
import type { ResmonRangeKey } from './resmonRange'

/** 「全部网卡合计」选项的键；网卡卡片用网卡名作键。 */
const ALL_KEY = '__all__'

const props = defineProps<{
  /** 最近一拍资源详情；尚未加载时为 null。 */
  detail: ResmonDetail | null
}>()

/** 曲线的两条序列（顺序与 frame.values 一致）。 */
const NET_SERIES: ResmonChartSeries[] = [
  { label: '接收', color: '#0891b2' },
  { label: '发送', color: '#f59e0b' },
]

/** 当前选中的曲线对象（ALL_KEY 或网卡名）。 */
const selection = ref<string>(ALL_KEY)
/** 当前曲线范围：默认实时。 */
const range = ref<ResmonRangeKey>('live')

/** 可选对象（卡片）：全部合计或一张网卡，各带接收 / 发送速率（字节/秒）。 */
interface NicOption {
  /** 「全部合计」用 ALL_KEY，网卡用网卡名。 */
  key: string
  /** 显示名。 */
  name: string
  /** 是否为虚拟接口（卡片上标注「虚拟」）。 */
  virtual: boolean
  receive: number
  transmit: number
}

/** 网卡列表：物理网卡在前、虚拟网卡在后，组内保持后端顺序（稳定排序）。 */
const nics = computed(() => {
  // 物理网卡记 0、虚拟网卡记 1，按此升序即「物理在前」。
  return [...(props.detail?.networks ?? [])].sort(
    (a, b) => Number(!isPhysicalNic(a)) - Number(!isPhysicalNic(b)),
  )
})

/** 物理网卡：虚拟接口（docker0、veth 等）的流量与物理网卡重复，不计入合计。 */
const physicalNics = computed(() => nics.value.filter(isPhysicalNic))

/** 可选对象：全部合计（只累加物理网卡）+ 每张网卡。 */
const options = computed<NicOption[]>(() => {
  const physical = physicalNics.value
  return [
    {
      key: ALL_KEY,
      name: '全部合计',
      virtual: false,
      receive: physical.reduce((acc, n) => acc + n.receive, 0),
      transmit: physical.reduce((acc, n) => acc + n.transmit, 0),
    },
    ...nics.value.map((n) => ({
      key: n.name,
      name: n.name,
      virtual: !isPhysicalNic(n),
      receive: n.receive,
      transmit: n.transmit,
    })),
  ]
})

/** 当前选中的对象；选中项已不存在时回退到全部合计。 */
const current = computed(() => options.value.find((o) => o.key === selection.value) ?? options.value[0])

/** 曲线标题。 */
const chartTitle = computed(() => (current.value.key === ALL_KEY ? '全部网卡合计' : current.value.name))

// 选中的网卡消失（如拔掉网线、接口下线）时回退到全部合计。
watch(nics, (list) => {
  if (selection.value !== ALL_KEY && !list.some((n) => n.name === selection.value)) selection.value = ALL_KEY
})

/** 历史曲线的基础定义：接收与发送。 */
const HISTORY_DEFS = computed<HistoryMetricDef[]>(() => [
  { metric: 'net.rx_bps', label: '接收', color: '#0891b2' },
  { metric: 'net.tx_bps', label: '发送', color: '#f59e0b' },
])
/** 历史曲线查询结果：选定单网卡按 label 过滤，全部合计只累加物理网卡（虚拟网卡流量与物理重复）。 */
const history = useResmonHistory(HISTORY_DEFS, range, {
  includeLabels: computed(() => (selection.value === ALL_KEY ? physicalNics.value.map((n) => n.name) : null)),
  filterLabel: computed(() => (selection.value === ALL_KEY ? null : selection.value)),
  sumLabels: computed(() => selection.value === ALL_KEY),
})
/** 历史档传给图表的序列：无点时用基础定义的占位空序列，保持历史模式（空图 + 图例「—」）而不回退实时曲线。 */
const historySeries = computed(() => {
  if (range.value === 'live') return undefined
  const series = history.series.value
  // 有历史点时按解析结果绘制；无点（新装、加载中或失败）时用基础定义的占位空序列，保持历史模式。
  return series.length > 0 ? toHistoryChartSeries(series) : placeholderHistoryChartSeries(HISTORY_DEFS.value)
})

/** 是否已有有效基线（决定速率能否显示）。 */
const valid = computed(() => props.detail?.ratesValid === true)

/** 「全部合计」当前是否有可显示的数值：基线有效且至少有一张物理网卡。 */
const totalAvailable = computed(() => valid.value && physicalNics.value.length > 0)

/** 当前拍的曲线数据是否有意义：基线无效时沿用上一个点；「全部合计」没有物理网卡时不画。 */
const frameUsable = computed(() => (current.value.key === ALL_KEY ? totalAvailable.value : valid.value))

/** 当前拍的曲线数据。 */
const frame = computed<ResmonChartFrame | null>(() => {
  if (!props.detail) return null
  return {
    ts: Math.floor(Date.now() / 1000),
    values: frameUsable.value ? [current.value.receive, current.value.transmit] : [],
    valid: frameUsable.value,
  }
})

/** 速率文本；基线无效、或「全部合计」没有物理网卡可加时显示「—」。 */
function rateText(option: NicOption, direction: 'receive' | 'transmit'): string {
  if (!valid.value || (option.key === ALL_KEY && !totalAvailable.value)) return NO_DATA
  return formatRate(option[direction])
}
</script>

<template>
  <section class="resmon-panel" data-testid="panel-network">
    <div v-if="!detail" class="loading-hint">加载中…</div>
    <template v-else>
      <p v-if="nics.length === 0" class="empty-hint">没有网卡</p>
      <div v-else class="cards" role="group" aria-label="选择曲线显示的网卡">
        <button
          v-for="o in options"
          :key="o.key"
          type="button"
          class="metric-card nic-card"
          :class="{ active: selection === o.key }"
          :data-testid="`nic-card-${o.key}`"
          @click="selection = o.key"
        >
          <div class="card-label">
            <span>{{ o.name }}</span>
            <span v-if="o.virtual" class="nic-badge" data-testid="nic-badge">虚拟</span>
          </div>
          <div class="card-sub">
            <span class="sub-label">发送</span>
            <span :data-testid="`nic-tx-${o.key}`">{{ rateText(o, 'transmit') }}</span>
          </div>
          <div class="card-sub">
            <span class="sub-label">接收</span>
            <span :data-testid="`nic-rx-${o.key}`">{{ rateText(o, 'receive') }}</span>
          </div>
        </button>
      </div>

      <div class="chart-card">
        <div class="chart-head">
          <div>
            <h3 data-testid="network-chart-title">{{ chartTitle }}</h3>
            <p class="chart-caption">吞吐（字节/秒）</p>
          </div>
          <ResmonRangeBar v-model="range" />
        </div>
        <p v-if="history.error.value" class="panel-error" data-testid="history-error">{{ history.error.value }}</p>
        <ResmonLineChart
          :series="NET_SERIES"
          :frame="frame"
          :history="historySeries"
          :format-value="formatRate"
          :format-axis="formatRate"
        />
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
.empty-hint {
  margin: 0;
  color: #94a3b8;
  font-size: 12px;
}
.cards {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
  gap: 10px;
}
/* 网卡卡片是可点击的选择按钮，外观与其它卡片一致，选中时高亮。 */
.nic-card {
  padding: 10px 12px;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  background: #f8fafc;
  color: inherit;
  font: inherit;
  text-align: left;
  cursor: pointer;
}
.nic-card.active {
  border-color: #93c5fd;
  background: #eff6ff;
}
.card-label {
  color: #64748b;
  font-size: 11px;
}
/* 虚拟网卡卡片上的「虚拟」标注。 */
.nic-badge {
  display: inline-block;
  margin-left: 6px;
  padding: 0 5px;
  border: 1px solid #cbd5e1;
  border-radius: 999px;
  color: #64748b;
  font-size: 10px;
  line-height: 16px;
  vertical-align: 1px;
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
.chart-card {
  padding: 10px;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  background: #fff;
}
.chart-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 8px;
  flex-wrap: wrap;
  margin-bottom: 6px;
}
.panel-error {
  padding: 8px 10px;
  border-radius: 6px;
  background: #fef2f2;
  color: #b91c1c;
  font-size: 12px;
}
.chart-card h3 {
  margin: 0 0 2px;
  font-size: 13px;
  color: #334155;
}
.chart-caption {
  margin: 0 0 6px;
  color: #64748b;
  font-size: 11px;
}
</style>
