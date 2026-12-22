<script setup lang="ts">
/**
 * 文件管理视图：左侧/顶部选择授权根，面包屑导航，目录列表与文件操作。
 * - 只读（ro）根隐藏新建、上传、重命名、复制、移动、删除操作；
 * - 删除操作前使用 ConfirmDialog 确认；
 * - 重命名/复制/移动使用小型表单，复制/移动目标为同一根内的相对路径。
 */
import { computed, onMounted, ref } from 'vue'
import ConfirmDialog from '../components/ConfirmDialog.vue'
import { useNotificationsStore } from '../stores/notifications'
import { formatBytes } from '../utils/format'
import {
  getMyRoots,
  listFiles,
  mkdir,
  renameFile,
  copyFile,
  moveFile,
  deleteFile,
  uploadFile,
  searchFiles,
  downloadUrl,
  type FileRoot,
  type FileItem,
  type SearchResult,
} from '../api/files'

const notifications = useNotificationsStore()

// ---------- 基础状态 ----------
/** 当前用户可访问的文件根。 */
const roots = ref<FileRoot[]>([])
/** 当前选中的根 id。 */
const rootId = ref<number | null>(null)
/** 当前目录相对根的路径（POSIX 风格，无首尾斜杠；根为空串）。 */
const currentPath = ref('')
/** 当前目录内容。 */
const items = ref<FileItem[]>([])
/** 列表是否被截断（后端分页上限）。 */
const truncated = ref(false)
/** 是否正在加载列表。 */
const loading = ref(false)
/** 根加载或列表加载错误信息。 */
const error = ref('')
/** 操作结果提示（页内展示）。 */
const statusMessage = ref('')

/** 当前根（用于权限判断与面包屑显示名）。 */
const currentRoot = computed<FileRoot | null>(
  () => roots.value.find((root) => root.id === rootId.value) ?? null,
)
/** 当前根是否可写。 */
const canWrite = computed(() => currentRoot.value?.access === 'rw')

/** 面包屑段落（不含根名）。 */
const pathSegments = computed(() => {
  if (!currentPath.value) return []
  const parts = currentPath.value.split('/').filter(Boolean)
  let acc = ''
  return parts.map((name) => {
    acc = acc ? `${acc}/${name}` : name
    return { name, path: acc }
  })
})

/** 提取异常文案。 */
function errorMessage(err: unknown): string {
  if (err instanceof Error && err.message) return err.message
  return String(err)
}

/** 设置页内提示并同步通知中心。 */
function setStatus(message: string): void {
  statusMessage.value = message
  notifications.notify(message)
}

/** 拼接相对路径。 */
function joinPath(dir: string, name: string): string {
  return dir ? `${dir}/${name}` : name
}

/** 格式化 mtime（秒）为本地时间字符串。 */
function formatTime(seconds: number): string {
  if (!seconds) return '-'
  const d = new Date(seconds * 1000)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

// ---------- 加载与导航 ----------

/** 加载当前根当前目录的列表。 */
async function loadList(): Promise<void> {
  if (rootId.value === null) return
  loading.value = true
  error.value = ''
  try {
    const result = await listFiles(rootId.value, currentPath.value, 1)
    items.value = result.items
    truncated.value = result.truncated
  } catch (err) {
    error.value = errorMessage(err)
    items.value = []
    truncated.value = false
  } finally {
    loading.value = false
  }
}

/** 加载授权根列表并进入第一个根。 */
async function loadRoots(): Promise<void> {
  error.value = ''
  try {
    roots.value = await getMyRoots()
    if (roots.value.length > 0) {
      rootId.value = roots.value[0].id
      currentPath.value = ''
      await loadList()
    } else {
      rootId.value = null
      items.value = []
    }
  } catch (err) {
    error.value = errorMessage(err)
  }
}

/** 切换根（来自下拉选择）。 */
async function onRootChange(event: Event): Promise<void> {
  const value = Number((event.target as HTMLSelectElement).value)
  rootId.value = Number.isFinite(value) ? value : null
  currentPath.value = ''
  searchResult.value = null
  searchError.value = ''
  await loadList()
}

/** 导航到指定相对目录。 */
async function navigate(path: string): Promise<void> {
  currentPath.value = path
  await loadList()
}

/** 点击目录项进入该目录。 */
async function openItem(item: FileItem): Promise<void> {
  if (item.type !== 'dir') return
  await navigate(joinPath(currentPath.value, item.name))
}

/** 返回上级目录（根目录时无操作）。 */
async function goUp(): Promise<void> {
  if (!currentPath.value) return
  const parts = currentPath.value.split('/').filter(Boolean)
  parts.pop()
  await navigate(parts.join('/'))
}

// ---------- 新建文件夹 ----------

/** 是否显示新建文件夹表单。 */
const showNewFolder = ref(false)
/** 新建文件夹名称输入。 */
const newFolderName = ref('')

/** 提交新建文件夹。 */
async function saveNewFolder(): Promise<void> {
  if (rootId.value === null) return
  const name = newFolderName.value.trim()
  if (!name) {
    setStatus('文件夹名称不能为空')
    return
  }
  try {
    await mkdir(rootId.value, joinPath(currentPath.value, name))
    showNewFolder.value = false
    newFolderName.value = ''
    setStatus(`已创建文件夹 ${name}`)
    await loadList()
  } catch (err) {
    setStatus(`新建文件夹失败：${errorMessage(err)}`)
  }
}

// ---------- 上传 ----------

/**
 * 文件选择变化后执行上传。
 * 上传完成后刷新列表；清空 input 以便再次选择同名文件。
 */
async function onUploadSelected(event: Event): Promise<void> {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file || rootId.value === null) return
  const targetRoot = rootId.value
  const targetDir = currentPath.value
  try {
    await uploadFile(targetRoot, targetDir, file)
    setStatus(`已上传 ${file.name}`)
    await loadList()
  } catch (err) {
    setStatus(`上传失败：${errorMessage(err)}`)
  } finally {
    input.value = ''
  }
}

// ---------- 搜索 ----------

/** 搜索关键字。 */
const searchQuery = ref('')
/** 搜索结果；null 表示未搜索。 */
const searchResult = ref<SearchResult | null>(null)
/** 搜索错误信息。 */
const searchError = ref('')

/** 执行当前目录下的递归搜索。 */
async function doSearch(): Promise<void> {
  if (rootId.value === null) return
  const q = searchQuery.value.trim()
  if (!q) {
    searchResult.value = null
    searchError.value = ''
    return
  }
  try {
    searchResult.value = await searchFiles(rootId.value, currentPath.value, q)
    searchError.value = ''
  } catch (err) {
    searchError.value = errorMessage(err)
    searchResult.value = null
  }
}

// ---------- 重命名 / 复制 / 移动 ----------

/** 小型操作表单类型。 */
type ActionKind = 'rename' | 'copy' | 'move'

/** 当前操作表单状态；null 表示关闭。 */
const actionEditor = ref<{
  kind: ActionKind
  item: FileItem
  sourcePath: string
  target: string
} | null>(null)

/** 操作表单标题。 */
const actionTitle = computed(() => {
  switch (actionEditor.value?.kind) {
    case 'rename':
      return '重命名'
    case 'copy':
      return '复制到（同根相对路径）'
    case 'move':
      return '移动到（同根相对路径）'
    default:
      return ''
  }
})

/** 打开操作表单并填充默认目标值。 */
function openAction(kind: ActionKind, item: FileItem): void {
  const sourcePath = joinPath(currentPath.value, item.name)
  let target = item.name
  if (kind === 'copy') target = `${sourcePath}.copy`
  if (kind === 'move') target = sourcePath
  actionEditor.value = { kind, item, sourcePath, target }
}

/** 提交重命名/复制/移动操作并刷新列表。 */
async function saveAction(): Promise<void> {
  const editor = actionEditor.value
  if (!editor || rootId.value === null) return
  const target = editor.target.trim()
  if (!target) {
    setStatus('目标不能为空')
    return
  }
  try {
    if (editor.kind === 'rename') {
      await renameFile(rootId.value, editor.sourcePath, target)
    } else if (editor.kind === 'copy') {
      await copyFile(rootId.value, editor.sourcePath, target)
    } else {
      await moveFile(rootId.value, editor.sourcePath, target)
    }
    actionEditor.value = null
    setStatus('操作成功')
    await loadList()
  } catch (err) {
    setStatus(`操作失败：${errorMessage(err)}`)
  }
}

// ---------- 删除 ----------

/** 待确认删除的目录项；非空时显示 ConfirmDialog。 */
const pendingDelete = ref<FileItem | null>(null)

/** 请求删除（展示确认框）。 */
function requestDelete(item: FileItem): void {
  pendingDelete.value = item
}

/** 确认删除：目录递归删除，文件直接删除。 */
async function confirmDelete(): Promise<void> {
  const item = pendingDelete.value
  if (!item || rootId.value === null) return
  const path = joinPath(currentPath.value, item.name)
  try {
    await deleteFile(rootId.value, path, item.type === 'dir')
    pendingDelete.value = null
    setStatus('删除成功')
    await loadList()
  } catch (err) {
    pendingDelete.value = null
    setStatus(`删除失败：${errorMessage(err)}`)
  }
}

onMounted(() => {
  void loadRoots()
})
</script>

<template>
  <section class="files-view">
    <header class="files-toolbar">
      <label class="root-picker">
        文件根
        <select :value="rootId ?? ''" data-testid="root-select" @change="onRootChange">
          <option v-for="root in roots" :key="root.id" :value="root.id">
            {{ root.name }}（{{ root.access }}）
          </option>
        </select>
      </label>
      <button type="button" data-testid="go-up" :disabled="!currentPath" @click="goUp">返回上级</button>
      <nav class="breadcrumb" data-testid="breadcrumb" aria-label="当前路径">
        <button type="button" class="link-button" @click="navigate('')">
          {{ currentRoot?.name ?? '根' }}
        </button>
        <template v-for="seg in pathSegments" :key="seg.path">
          <span class="sep">/</span>
          <button type="button" class="link-button" @click="navigate(seg.path)">{{ seg.name }}</button>
        </template>
      </nav>
      <div class="toolbar-actions">
        <button v-if="canWrite" type="button" data-testid="new-folder" @click="showNewFolder = !showNewFolder">
          新建文件夹
        </button>
        <input
          v-if="canWrite"
          type="file"
          data-testid="upload-input"
          class="upload-input"
          aria-label="上传文件"
          @change="onUploadSelected"
        />
      </div>
    </header>

    <form v-if="canWrite && showNewFolder" class="new-folder-form" data-testid="new-folder-form" @submit.prevent="saveNewFolder">
      <input v-model="newFolderName" data-testid="new-folder-input" placeholder="文件夹名称" />
      <button type="button" data-testid="new-folder-save" @click="saveNewFolder">创建</button>
      <button type="button" @click="showNewFolder = false">取消</button>
    </form>

    <form class="search-form" data-testid="search-form" @submit.prevent="doSearch">
      <input v-model="searchQuery" data-testid="search-input" placeholder="搜索当前目录下的名称" />
      <button type="submit">搜索</button>
    </form>

    <p v-if="statusMessage" class="files-message" data-testid="files-message">{{ statusMessage }}</p>
    <div v-if="error" class="panel-error" data-testid="files-error">加载失败：{{ error }}</div>
    <div v-if="searchError" class="panel-error">搜索失败：{{ searchError }}</div>
    <div v-if="loading" class="files-loading">加载中…</div>
    <p
      v-if="!loading && !error && roots.length === 0"
      class="empty-hint"
      data-testid="files-empty"
    >
      暂无可用文件空间，请联系管理员在系统设置中授权。
    </p>

    <div v-if="searchResult" class="search-results" data-testid="search-results">
      <h3>搜索结果（{{ searchResult.items.length }}）</h3>
      <ul>
        <li v-for="item in searchResult.items" :key="`${item.type}-${item.name}`">
          {{ item.name }}（{{ item.type === 'dir' ? '目录' : formatBytes(item.size) }}）
        </li>
        <li v-if="searchResult.items.length === 0" class="empty-hint">没有匹配项</li>
      </ul>
      <p v-if="searchResult.truncated" class="truncated-hint" data-testid="search-truncated">
        结果已截断，仅显示部分匹配项。
      </p>
    </div>

    <table v-if="roots.length > 0" class="data-table" data-testid="files-table">
      <thead>
        <tr>
          <th>名称</th>
          <th>大小</th>
          <th>修改时间</th>
          <th>操作</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="item in items" :key="item.name" :data-testid="`item-${item.name}`">
          <td>
            <button
              v-if="item.type === 'dir'"
              type="button"
              class="link-button"
              :data-testid="`open-${item.name}`"
              @click="openItem(item)"
            >
              {{ item.name }}/
            </button>
            <span v-else>{{ item.name }}</span>
          </td>
          <td>{{ item.type === 'dir' ? '-' : formatBytes(item.size) }}</td>
          <td>{{ formatTime(item.mtime) }}</td>
          <td class="row-actions">
            <template v-if="canWrite">
              <button type="button" :data-testid="`rename-${item.name}`" @click="openAction('rename', item)">
                重命名
              </button>
              <button type="button" :data-testid="`copy-${item.name}`" @click="openAction('copy', item)">
                复制
              </button>
              <button type="button" :data-testid="`move-${item.name}`" @click="openAction('move', item)">
                移动
              </button>
              <button type="button" :data-testid="`delete-${item.name}`" @click="requestDelete(item)">
                删除
              </button>
            </template>
            <a
              v-if="item.type !== 'dir' && rootId !== null"
              :href="downloadUrl(rootId, joinPath(currentPath, item.name))"
              :data-testid="`download-${item.name}`"
              download
            >
              下载
            </a>
          </td>
        </tr>
        <tr v-if="items.length === 0 && !loading">
          <td colspan="4" class="empty-hint">空目录</td>
        </tr>
      </tbody>
    </table>
    <p v-if="truncated" class="truncated-hint">目录内容较多，当前仅显示部分条目。</p>

    <!-- 重命名/复制/移动小型表单 -->
    <div v-if="actionEditor" class="modal-overlay">
      <div class="modal-card" data-testid="file-action-form">
        <h3>{{ actionTitle }}</h3>
        <p class="modal-hint">源：{{ actionEditor.sourcePath }}</p>
        <input v-model="actionEditor.target" data-testid="action-target-input" />
        <div class="modal-actions">
          <button type="button" @click="actionEditor = null">取消</button>
          <button type="button" data-testid="action-save" @click="saveAction">确定</button>
        </div>
      </div>
    </div>

    <!-- 删除确认 -->
    <ConfirmDialog
      v-if="pendingDelete"
      title="删除确认"
      :message="pendingDelete.type === 'dir'
        ? `确认递归删除目录 ${pendingDelete.name} 及其全部内容？`
        : `确认删除文件 ${pendingDelete.name}？`"
      confirm-text="删除"
      @confirm="confirmDelete"
      @cancel="pendingDelete = null"
    />
  </section>
</template>

<style scoped>
.files-view {
  display: flex;
  flex-direction: column;
  gap: 10px;
  height: 100%;
  padding: 14px;
  box-sizing: border-box;
  overflow: auto;
  color: #0f172a;
  font-family: system-ui, -apple-system, 'Segoe UI', sans-serif;
  font-size: 13px;
}
.files-toolbar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}
.root-picker {
  display: flex;
  align-items: center;
  gap: 6px;
  color: #475569;
  font-size: 12px;
}
.root-picker select,
.files-toolbar button,
.new-folder-form input,
.search-form input,
.modal-card input {
  padding: 5px 8px;
  border: 1px solid #cbd5e1;
  border-radius: 5px;
  font-size: 13px;
  font-family: inherit;
}
.files-toolbar button {
  background: #fff;
  cursor: pointer;
}
.files-toolbar button:disabled {
  opacity: 0.5;
  cursor: default;
}
.breadcrumb {
  display: flex;
  align-items: center;
  gap: 4px;
  flex: 1;
  min-width: 160px;
  overflow: hidden;
  white-space: nowrap;
}
.breadcrumb .sep {
  color: #94a3b8;
}
.link-button {
  padding: 0;
  border: none;
  background: transparent;
  color: #2563eb;
  cursor: pointer;
  font-size: inherit;
  text-align: left;
}
.toolbar-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}
.upload-input {
  max-width: 170px;
  font-size: 12px;
}
.new-folder-form,
.search-form {
  display: flex;
  gap: 6px;
}
.new-folder-form button,
.search-form button {
  padding: 5px 10px;
  border: 1px solid #cbd5e1;
  border-radius: 5px;
  background: #fff;
  cursor: pointer;
  font-size: 12px;
}
.files-message {
  margin: 0;
  padding: 7px 10px;
  border-radius: 6px;
  background: #ecfdf5;
  color: #047857;
  font-size: 12px;
}
.panel-error {
  padding: 8px 10px;
  border-radius: 6px;
  background: #fef2f2;
  color: #b91c1c;
  font-size: 12px;
}
.files-loading {
  color: #64748b;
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
}
.data-table th {
  color: #64748b;
  font-size: 12px;
}
.row-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}
.row-actions button {
  padding: 2px 7px;
  border: 1px solid #cbd5e1;
  border-radius: 4px;
  background: #fff;
  cursor: pointer;
  font-size: 12px;
}
.row-actions a {
  color: #2563eb;
  font-size: 12px;
}
.empty-hint {
  color: #94a3b8;
  text-align: center !important;
}
.truncated-hint {
  margin: 0;
  color: #b45309;
  font-size: 12px;
}
.search-results {
  padding: 10px;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  background: #f8fafc;
}
.search-results h3 {
  margin: 0 0 6px;
  font-size: 13px;
}
.search-results ul {
  margin: 0;
  padding-left: 18px;
}
.modal-overlay {
  position: fixed;
  inset: 0;
  z-index: 10000;
  display: flex;
  align-items: center;
  justify-content: center;
  background: rgba(15, 23, 42, 0.35);
}
.modal-card {
  display: flex;
  flex-direction: column;
  gap: 8px;
  width: min(420px, calc(100vw - 32px));
  padding: 18px;
  border-radius: 10px;
  background: #fff;
  box-shadow: 0 18px 48px rgba(15, 23, 42, 0.25);
}
.modal-card h3 {
  margin: 0;
  font-size: 15px;
}
.modal-hint {
  margin: 0;
  color: #64748b;
  font-size: 12px;
  word-break: break-all;
}
.modal-actions {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}
.modal-actions button {
  padding: 5px 12px;
  border: 1px solid #cbd5e1;
  border-radius: 5px;
  background: #fff;
  cursor: pointer;
  font-size: 12px;
}
</style>
