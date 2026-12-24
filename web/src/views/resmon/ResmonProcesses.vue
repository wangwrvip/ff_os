<script setup lang="ts">
/**
 * 进程面板：只读表格，不提供任何操作按钮。
 * - 默认按 CPU 降序；点击列头按该列降序开始，同列再点切换升序；
 * - 排序方式持久化到 localStorage（键 ffos.resmon.processSort），重新打开后沿用；
 * - valid 为 false 时 CPU 与读写速率显示「—」；状态列显示中文。
 * 只接收 list（由主视图的 processes 轮询提供），自己不请求接口。
 */
import { computed, ref, watch } from 'vue'
import type { ResmonProcess, ResmonProcessList } from '../../api/resmon'
import { formatBytes } from '../../stores/metrics'
import { NO_DATA, formatPercent, formatRate, processStateText } from './resmonFormat'

/** 可排序的列键（与 ResmonProcess 字段一一对应）。 */
type SortKey = 'name' | 'pid' | 'user' | 'state' | 'cpu' | 'memory' | 'readBps' | 'writeBps'
/** 排序方向。 */
type SortDir = 'asc' | 'desc'
/** 排序方式。 */
interface SortSpec {
  key: SortKey
  dir: SortDir
}

/** 排序持久化使用的 localStorage 键。 */
const SORT_STORAGE_KEY = 'ffos.resmon.processSort'
/** 默认排序：CPU 降序。 */
const DEFAULT_SORT: SortSpec = { key: 'cpu', dir: 'desc' }

/** 列定义（顺序即表格列顺序，label 为列头文字）。 */
const COLUMNS: ReadonlyArray<{ key: SortKey; label: string }> = [
  { key: 'name', label: '名称' },
  { key: 'pid', label: 'PID' },
  { key: 'user', label: '用户' },
  { key: 'state', label: '状态' },
  { key: 'cpu', label: 'CPU%' },
  { key: 'memory', label: '内存' },
  { key: 'readBps', label: '磁盘读' },
  { key: 'writeBps', label: '磁盘写' },
]
/** 文本列（按 locale 字母序比较），其余为数值列。 */
const TEXT_KEYS: ReadonlySet<SortKey> = new Set<SortKey>(['name', 'user', 'state'])

const props = defineProps<{
  /** 最近一拍进程列表；尚未加载时为 null。 */
  list: ResmonProcessList | null
}>()

/**
 * 从 localStorage 读取排序方式。
 * 返回：合法的排序方式；缺失、JSON 损坏或键值不在允许范围时返回默认排序。
 */
function loadSort(): SortSpec {
  try {
    const raw = localStorage.getItem(SORT_STORAGE_KEY)
    if (!raw) return DEFAULT_SORT
    const parsed = JSON.parse(raw) as Partial<SortSpec> | null
    if (
      parsed &&
      typeof parsed.key === 'string' &&
      COLUMNS.some((c) => c.key === parsed.key) &&
      (parsed.dir === 'asc' || parsed.dir === 'desc')
    ) {
      return { key: parsed.key as SortKey, dir: parsed.dir }
    }
  } catch {
    // localStorage 不可用或内容损坏：使用默认排序。
  }
  return DEFAULT_SORT
}

/** 当前排序方式（挂载时从 localStorage 恢复）。 */
const sort = ref<SortSpec>(loadSort())

// 用户改变排序后立即持久化。
watch(sort, (value) => {
  try {
    localStorage.setItem(SORT_STORAGE_KEY, JSON.stringify(value))
  } catch {
    // localStorage 不可用时忽略：排序仍然生效，只是不持久化。
  }
})

/**
 * 切换排序：点击当前列切换升降序，点击其它列从降序开始。
 * 参数：key — 被点击的列键。
 */
function toggleSort(key: SortKey): void {
  if (sort.value.key === key) {
    sort.value = { key, dir: sort.value.dir === 'desc' ? 'asc' : 'desc' }
  } else {
    sort.value = { key, dir: 'desc' }
  }
}

/**
 * 单元格取值：文本列返回字符串，数值列返回数值。
 * 参数：process — 进程行；key — 列键。
 * 返回：该列的原始值。
 */
function columnValue(process: ResmonProcess, key: SortKey): string | number {
  return process[key]
}

/**
 * 两行在某一列上的比较结果。
 * 返回：负数 a 在前、正数 b 在前、0 相等。文本列按 locale 字母序，数值列按数值差。
 */
function compareBy(a: ResmonProcess, b: ResmonProcess, key: SortKey): number {
  const va = columnValue(a, key)
  const vb = columnValue(b, key)
  if (TEXT_KEYS.has(key)) return String(va).localeCompare(String(vb))
  return (va as number) - (vb as number)
}

/** 排序后的进程行；列值相同时按 PID 升序，避免相同值的行来回跳动。 */
const sortedProcesses = computed(() => {
  const { key, dir } = sort.value
  const sign = dir === 'desc' ? -1 : 1
  return [...(props.list?.processes ?? [])].sort((a, b) => {
    const r = compareBy(a, b, key) * sign
    return r !== 0 ? r : a.pid - b.pid
  })
})

/** 是否已有有效基线（决定 CPU 与读写速率能否显示）。 */
const valid = computed(() => props.list?.valid === true)

/**
 * 列头的 aria-sort 取值，供屏幕阅读器与样式箭头使用。
 * 参数：key — 列键。
 * 返回：当前排序列为 ascending / descending，其它列为 none。
 */
function ariaSort(key: SortKey): 'ascending' | 'descending' | 'none' {
  if (sort.value.key !== key) return 'none'
  return sort.value.dir === 'asc' ? 'ascending' : 'descending'
}
</script>

<template>
  <section class="resmon-panel" data-testid="panel-processes">
    <div v-if="!list" class="loading-hint">加载中…</div>
    <p v-else-if="list.processes.length === 0" class="empty-hint">没有进程</p>
    <table v-else class="data-table" data-testid="process-table">
      <thead>
        <tr>
          <th
            v-for="col in COLUMNS"
            :key="col.key"
            :aria-sort="ariaSort(col.key)"
            :data-testid="`sort-column-${col.key}`"
          >
            <button type="button" class="sort-button" :data-testid="`sort-header-${col.key}`" @click="toggleSort(col.key)">{{
              col.label
            }}</button>
          </th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="p in sortedProcesses" :key="p.pid" :data-testid="`process-row-${p.pid}`">
          <td data-testid="process-name">{{ p.name }}</td>
          <td class="num" data-testid="process-pid">{{ p.pid }}</td>
          <td data-testid="process-user">{{ p.user }}</td>
          <td data-testid="process-state">{{ processStateText(p.state) }}</td>
          <td class="num" data-testid="process-cpu">{{ valid ? formatPercent(p.cpu) : NO_DATA }}</td>
          <td class="num" data-testid="process-memory">{{ formatBytes(p.memory) }}</td>
          <td class="num" data-testid="process-read">{{ valid ? formatRate(p.readBps) : NO_DATA }}</td>
          <td class="num" data-testid="process-write">{{ valid ? formatRate(p.writeBps) : NO_DATA }}</td>
        </tr>
      </tbody>
    </table>
  </section>
</template>

<style scoped>
.resmon-panel {
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.loading-hint,
.empty-hint {
  margin: 0;
  color: #94a3b8;
  font-size: 12px;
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
  padding: 0;
}
.data-table .num {
  text-align: right;
  font-variant-numeric: tabular-nums;
}
/* 列头按钮只负责排序，外观与普通表头一致。 */
.sort-button {
  padding: 6px 8px;
  border: none;
  background: transparent;
  color: inherit;
  font: inherit;
  cursor: pointer;
}
.sort-button:hover {
  color: #1d4ed8;
}
/* 排序方向箭头由 aria-sort 决定，不进入按钮文本。 */
th[aria-sort='ascending'] .sort-button::after {
  content: ' ▲';
}
th[aria-sort='descending'] .sort-button::after {
  content: ' ▼';
}
</style>
