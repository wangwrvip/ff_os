<script setup lang="ts">
/**
 * 资源管理器主视图（内置应用 resource-manager，TASK-005）。
 * - 顶层分区「性能」（默认）与「进程」；
 * - 性能下五个子标签：概览（默认）、CPU、内存、网络、磁盘，共享同一个 summary 轮询（3 秒），数据通过 props 下发；
 * - CPU、内存、网络、磁盘子标签的曲线区提供「实时 / 1 小时 / 6 小时 / 24 小时 / 7 天」范围切换，历史档查询 /api/v1/resmon/history；
 * - processes 轮询仅在「进程」分区激活时运行，且当前用户不是管理员时不请求、直接显示提示；
 * - 请求失败时保留上一次的数据并显示错误提示，不打断后续轮询（见 useResmonPolling）；
 * - 卸载时停止两个轮询。
 * 本应用只读，不提供任何写操作。
 */
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { getResmonProcesses, getResmonSummary, type ResmonDetail, type ResmonProcessList } from '../api/resmon'
import { useAuthStore } from '../stores/auth'
import { useResmonPolling } from './resmon/useResmonPolling'
import ResmonOverview from './resmon/ResmonOverview.vue'
import ResmonCpu from './resmon/ResmonCpu.vue'
import ResmonMemory from './resmon/ResmonMemory.vue'
import ResmonNetwork from './resmon/ResmonNetwork.vue'
import ResmonDisk from './resmon/ResmonDisk.vue'
import ResmonProcesses from './resmon/ResmonProcesses.vue'

/** 顶层分区键。 */
type Section = 'performance' | 'processes'
/** 性能分区的子标签键。 */
type PerformanceTab = 'overview' | 'cpu' | 'memory' | 'network' | 'disk'

/** 顶层分区定义。 */
const SECTIONS: ReadonlyArray<{ key: Section; label: string }> = [
  { key: 'performance', label: '性能' },
  { key: 'processes', label: '进程' },
]
/** 性能分区的子标签定义。 */
const TABS: ReadonlyArray<{ key: PerformanceTab; label: string }> = [
  { key: 'overview', label: '概览' },
  { key: 'cpu', label: 'CPU' },
  { key: 'memory', label: '内存' },
  { key: 'network', label: '网络' },
  { key: 'disk', label: '磁盘' },
]

const auth = useAuthStore()
/** 当前用户是否为管理员（决定进程列表是否可用）。 */
const isAdmin = computed(() => auth.user?.role === 'admin')

/** 当前顶层分区。 */
const section = ref<Section>('performance')
/** 当前子标签。 */
const tab = ref<PerformanceTab>('overview')

/** 最近一拍资源详情；请求失败时保持不变，子面板继续显示上一次的数据。 */
const detail = ref<ResmonDetail | null>(null)
/** 最近一拍进程列表；请求失败时保持不变。 */
const processList = ref<ResmonProcessList | null>(null)

// 性能分区共享的 summary 轮询。
const summaryPolling = useResmonPolling({
  fetcher: getResmonSummary,
  onData: (data) => {
    detail.value = data
  },
})
// 进程分区的 processes 轮询；非管理员即使 start 也不请求。
const processesPolling = useResmonPolling({
  fetcher: getResmonProcesses,
  onData: (data) => {
    processList.value = data
  },
  enabled: () => isAdmin.value,
})

// 分区切换驱动两个轮询的启停；immediate 使默认分区在 setup 阶段就开始轮询，
// 此时处于组件作用域内，轮询会把 stop 登记为作用域清理函数。
watch(
  section,
  (value) => {
    if (value === 'performance') {
      summaryPolling.start()
      processesPolling.stop()
    } else {
      summaryPolling.stop()
      processesPolling.start()
    }
  },
  { immediate: true },
)

// 两个轮询都显式停止：processes 轮询首次 start 发生在点击事件里，不在组件作用域内。
onBeforeUnmount(() => {
  summaryPolling.stop()
  processesPolling.stop()
})

// 错误文案提升为顶层 ref，模板中自动解包。
const summaryError = summaryPolling.error
const processesError = processesPolling.error
</script>

<template>
  <section class="resource-monitor-view" data-testid="resource-monitor-view">
    <header class="resmon-header">
      <h2>资源管理器</h2>
      <nav class="section-tabs" aria-label="顶层分区">
        <button
          v-for="s in SECTIONS"
          :key="s.key"
          type="button"
          class="section-tab"
          :class="{ active: section === s.key }"
          :data-testid="`section-${s.key}`"
          @click="section = s.key"
        >{{ s.label }}</button>
      </nav>
    </header>

    <div v-if="section === 'performance' && summaryError" class="panel-error" data-testid="panel-error">{{
      summaryError
    }}</div>
    <div v-else-if="section === 'processes' && processesError" class="panel-error" data-testid="panel-error">{{
      processesError
    }}</div>

    <template v-if="section === 'performance'">
      <nav class="sub-tabs" aria-label="性能子标签">
        <button
          v-for="t in TABS"
          :key="t.key"
          type="button"
          class="sub-tab"
          :class="{ active: tab === t.key }"
          :data-testid="`tab-${t.key}`"
          @click="tab = t.key"
        >{{ t.label }}</button>
      </nav>

      <ResmonOverview v-if="tab === 'overview'" :detail="detail" />
      <ResmonCpu v-else-if="tab === 'cpu'" :detail="detail" />
      <ResmonMemory v-else-if="tab === 'memory'" :detail="detail" />
      <ResmonNetwork v-else-if="tab === 'network'" :detail="detail" />
      <ResmonDisk v-else :detail="detail" />
    </template>

    <p v-else-if="!isAdmin" class="empty-hint" data-testid="processes-forbidden">仅管理员可查看进程列表</p>
    <ResmonProcesses v-else :list="processList" />
  </section>
</template>

<style scoped>
.resource-monitor-view {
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
.resmon-header {
  display: flex;
  align-items: center;
  gap: 16px;
}
.resmon-header h2 {
  margin: 0;
  font-size: 16px;
}
.section-tabs {
  display: flex;
  gap: 6px;
}
.section-tab {
  padding: 6px 14px;
  border: 1px solid transparent;
  border-radius: 6px;
  background: transparent;
  color: #475569;
  cursor: pointer;
  font-size: 13px;
}
.section-tab.active {
  background: #1d4ed8;
  border-color: #1d4ed8;
  color: #fff;
  font-weight: 600;
}
.sub-tabs {
  display: flex;
  gap: 6px;
  border-bottom: 1px solid #e2e8f0;
  padding-bottom: 8px;
}
.sub-tab {
  padding: 6px 12px;
  border: 1px solid transparent;
  border-radius: 6px;
  background: transparent;
  color: #475569;
  cursor: pointer;
  font-size: 13px;
}
.sub-tab.active {
  background: #eff6ff;
  border-color: #93c5fd;
  color: #1d4ed8;
  font-weight: 600;
}
.panel-error {
  padding: 8px 10px;
  border-radius: 6px;
  background: #fef2f2;
  color: #b91c1c;
  font-size: 12px;
}
.empty-hint {
  margin: 0;
  padding: 16px;
  color: #64748b;
  font-size: 13px;
  text-align: center;
  border: 1px dashed #cbd5e1;
  border-radius: 8px;
}
</style>
