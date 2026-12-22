<script setup lang="ts">
/**
 * 应用中心视图：展示当前用户可见的应用及状态；
 * 管理员可上传 .opkg 安装、启停/重启/卸载、编辑自启与授权用户；
 * 所有用户可查看授权应用的日志；卸载前使用 ConfirmDialog 确认。
 */
import { computed, onMounted, ref } from 'vue'
import ConfirmDialog from '../components/ConfirmDialog.vue'
import AppIcon from '../components/AppIcon.vue'
import { useAuthStore } from '../stores/auth'
import { useNotificationsStore } from '../stores/notifications'
import { appIconURL, useAppsStore } from '../stores/apps'
import type { AppView } from '../api/apps'

const auth = useAuthStore()
const notifications = useNotificationsStore()
const store = useAppsStore()

/** 当前是否管理员。 */
const isAdmin = computed(() => auth.user?.role === 'admin')
/** 列表加载中。 */
const loading = ref(false)
/** 操作结果提示。 */
const message = ref('')
/** 列表加载/操作错误。 */
const errorText = ref('')
/** 是否正在上传安装。 */
const installing = ref(false)

/** 提取异常文案。 */
function errorMessage(err: unknown): string {
  if (err instanceof Error && err.message) return err.message
  return String(err)
}

/** 设置提示并同步通知中心。 */
function setMessage(text: string): void {
  message.value = text
  notifications.notify(text)
}

/** 状态英文值转中文标签。 */
function statusLabel(status: string): string {
  switch (status) {
    case 'running':
      return '运行中'
    case 'stopped':
      return '已停止'
    case 'static':
      return '静态'
    default:
      return status
  }
}

/** 初始加载应用列表。 */
async function loadApps(): Promise<void> {
  loading.value = true
  errorText.value = ''
  try {
    await store.load()
  } catch (err) {
    errorText.value = `加载应用列表失败：${errorMessage(err)}`
  } finally {
    loading.value = false
  }
}

/** 选择 .opkg 文件后上传安装。 */
async function onInstallSelected(event: Event): Promise<void> {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) return
  installing.value = true
  errorText.value = ''
  try {
    await store.install(file)
    setMessage(`已安装 ${file.name}`)
  } catch (err) {
    const msg = `安装失败：${errorMessage(err)}`
    errorText.value = msg
    notifications.notify(msg)
  } finally {
    installing.value = false
    input.value = ''
  }
}

/** 启动服务应用。 */
async function onStart(app: AppView): Promise<void> {
  try {
    await store.start(app.id)
    setMessage(`已启动 ${app.name}`)
  } catch (err) {
    const msg = `启动失败：${errorMessage(err)}`
    errorText.value = msg
    notifications.notify(msg)
  }
}

/** 停止服务应用。 */
async function onStop(app: AppView): Promise<void> {
  try {
    await store.stop(app.id)
    setMessage(`已停止 ${app.name}`)
  } catch (err) {
    const msg = `停止失败：${errorMessage(err)}`
    errorText.value = msg
    notifications.notify(msg)
  }
}

/** 重启服务应用。 */
async function onRestart(app: AppView): Promise<void> {
  try {
    await store.restart(app.id)
    setMessage(`已重启 ${app.name}`)
  } catch (err) {
    const msg = `重启失败：${errorMessage(err)}`
    errorText.value = msg
    notifications.notify(msg)
  }
}

/** 切换自启开关。 */
async function onToggleAutostart(app: AppView, event: Event): Promise<void> {
  const checked = (event.target as HTMLInputElement).checked
  try {
    await store.update(app.id, { autostart: checked })
    setMessage(checked ? `已开启 ${app.name} 自启` : `已关闭 ${app.name} 自启`)
  } catch (err) {
    const msg = `更新自启失败：${errorMessage(err)}`
    errorText.value = msg
    notifications.notify(msg)
  }
}

/** 更新允许访问的用户 id 列表（逗号分隔输入）。 */
async function onAllowedUsersChange(app: AppView, event: Event): Promise<void> {
  const raw = (event.target as HTMLInputElement).value
  const ids = raw
    .split(/[,，\s]+/)
    .map((part) => Number(part.trim()))
    .filter((n) => Number.isInteger(n) && n > 0)
  try {
    await store.update(app.id, { allowedUserIds: ids })
    setMessage(`已更新 ${app.name} 的授权用户`)
  } catch (err) {
    const msg = `更新授权失败：${errorMessage(err)}`
    errorText.value = msg
    notifications.notify(msg)
  }
}

// 卸载确认状态。
/** 待确认卸载的应用；非空时显示 ConfirmDialog。 */
const pendingUninstall = ref<AppView | null>(null)
/** 卸载时是否同时删除应用数据目录（默认保留）。 */
const deleteData = ref(false)

/** 打开卸载确认框。 */
function requestUninstall(app: AppView): void {
  deleteData.value = false
  pendingUninstall.value = app
}

/** 确认卸载。 */
async function confirmUninstall(): Promise<void> {
  const app = pendingUninstall.value
  if (!app) return
  pendingUninstall.value = null
  try {
    await store.uninstall(app.id, deleteData.value)
    setMessage(`已卸载 ${app.name}`)
  } catch (err) {
    const msg = `卸载失败：${errorMessage(err)}`
    errorText.value = msg
    notifications.notify(msg)
  }
}

// 日志弹窗状态。
/** 正在查看日志的应用；非空时显示日志弹窗。 */
const logsApp = ref<AppView | null>(null)
/** 日志行。 */
const logsLines = ref<string[]>([])
/** 日志加载错误。 */
const logsError = ref('')

/** 打开日志弹窗并加载日志。 */
async function openLogs(app: AppView): Promise<void> {
  logsApp.value = app
  logsLines.value = []
  logsError.value = ''
  try {
    logsLines.value = await store.logs(app.id)
  } catch (err) {
    logsError.value = `加载日志失败：${errorMessage(err)}`
  }
}

onMounted(() => {
  void loadApps()
})
</script>

<template>
  <section class="apps-view">
    <header class="apps-header">
      <h2>应用中心</h2>
      <label v-if="isAdmin" class="install-control" :class="{ busy: installing }">
        {{ installing ? '安装中…' : '安装应用（.opkg）' }}
        <input
          type="file"
          accept=".opkg,.tar.gz"
          data-testid="app-install-input"
          :disabled="installing"
          @change="onInstallSelected"
        />
      </label>
    </header>

    <p v-if="message" class="apps-message" data-testid="apps-message">{{ message }}</p>
    <div v-if="errorText" class="panel-error" data-testid="apps-error">{{ errorText }}</div>
    <div v-if="loading" class="hint">加载中…</div>

    <table class="data-table" data-testid="apps-table">
      <thead>
        <tr>
          <th>应用</th>
          <th>版本</th>
          <th>状态</th>
          <th>自启</th>
          <th>允许用户</th>
          <th>操作</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="app in store.apps" :key="app.id" :data-testid="`app-row-${app.id}`">
          <td class="app-name-cell">
            <AppIcon class="app-icon" :icon="app.icon" :icon-url="appIconURL(app.id)" />
            <div>
              <strong>{{ app.name }}</strong>
              <div class="app-desc">{{ app.description }}</div>
              <div class="app-id">{{ app.id }}</div>
            </div>
          </td>
          <td>{{ app.version }}</td>
          <td>
            <span class="status-badge" :class="`status-${app.status}`" :data-testid="`app-status-${app.id}`">
              {{ statusLabel(app.status) }}
            </span>
          </td>
          <td>
            <template v-if="isAdmin">
              <input
                type="checkbox"
                :checked="app.autostart"
                :data-testid="`app-autostart-${app.id}`"
                @change="onToggleAutostart(app, $event)"
              />
            </template>
            <template v-else>{{ app.autostart ? '是' : '否' }}</template>
          </td>
          <td>
            <template v-if="isAdmin">
              <input
                class="allowed-input"
                :value="app.allowedUserIds.join(',')"
                :data-testid="`app-allowed-${app.id}`"
                placeholder="用户ID，逗号分隔"
                @change="onAllowedUsersChange(app, $event)"
              />
            </template>
            <template v-else>{{ app.allowedUserIds.join(',') || '-' }}</template>
          </td>
          <td class="row-actions">
            <template v-if="isAdmin">
              <button
                v-if="app.status !== 'static' && app.status !== 'running'"
                type="button"
                :data-testid="`app-start-${app.id}`"
                @click="onStart(app)"
              >
                启动
              </button>
              <button
                v-if="app.status === 'running'"
                type="button"
                :data-testid="`app-stop-${app.id}`"
                @click="onStop(app)"
              >
                停止
              </button>
              <button
                v-if="app.status !== 'static'"
                type="button"
                :data-testid="`app-restart-${app.id}`"
                @click="onRestart(app)"
              >
                重启
              </button>
              <button type="button" :data-testid="`app-uninstall-${app.id}`" @click="requestUninstall(app)">
                卸载
              </button>
            </template>
            <button
              v-if="isAdmin"
              type="button"
              :data-testid="`app-logs-${app.id}`"
              @click="openLogs(app)"
            >
              日志
            </button>
          </td>
        </tr>
        <tr v-if="store.apps.length === 0 && !loading">
          <td colspan="6" class="empty-hint">暂无应用</td>
        </tr>
      </tbody>
    </table>

    <!-- 卸载确认 -->
    <ConfirmDialog
      v-if="pendingUninstall"
      title="卸载应用"
      :message="`确认卸载 ${pendingUninstall.name}（${pendingUninstall.id}）？`"
      confirm-text="卸载"
      @confirm="confirmUninstall"
      @cancel="pendingUninstall = null"
    >
      <label class="uninstall-option">
        <input v-model="deleteData" type="checkbox" data-testid="uninstall-delete-data" />
        同时删除应用数据目录
      </label>
    </ConfirmDialog>

    <!-- 日志弹窗 -->
    <div v-if="logsApp" class="modal-overlay">
      <div class="modal-card" data-testid="app-logs-dialog">
        <h3>日志：{{ logsApp.name }}</h3>
        <p v-if="logsError" class="form-error">{{ logsError }}</p>
        <pre class="logs" data-testid="app-logs-content">{{ logsLines.join('\n') }}</pre>
        <div class="modal-actions">
          <button type="button" @click="logsApp = null">关闭</button>
        </div>
      </div>
    </div>
  </section>
</template>

<style scoped>
.apps-view {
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
.apps-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}
.apps-header h2 {
  margin: 0;
  font-size: 16px;
}
.install-control {
  padding: 6px 10px;
  border: 1px dashed #93c5fd;
  border-radius: 6px;
  background: #eff6ff;
  color: #1d4ed8;
  cursor: pointer;
  font-size: 12px;
}
.install-control.busy {
  opacity: 0.6;
}
.install-control input {
  margin-left: 6px;
  max-width: 160px;
  font-size: 12px;
}
.apps-message {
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
.hint {
  color: #64748b;
  font-size: 12px;
}
.data-table {
  width: 100%;
  border-collapse: collapse;
}
.data-table th,
.data-table td {
  padding: 7px 8px;
  border-bottom: 1px solid #e2e8f0;
  text-align: left;
  vertical-align: top;
}
.data-table th {
  color: #64748b;
  font-size: 12px;
}
.app-name-cell {
  display: flex;
  gap: 8px;
}
.app-icon {
  font-size: 18px;
}
.app-desc {
  color: #64748b;
  font-size: 12px;
}
.app-id {
  color: #94a3b8;
  font-size: 11px;
}
.status-badge {
  display: inline-block;
  padding: 2px 8px;
  border-radius: 999px;
  background: #e2e8f0;
  color: #334155;
  font-size: 12px;
}
.status-running {
  background: #dcfce7;
  color: #166534;
}
.status-stopped {
  background: #fee2e2;
  color: #991b1b;
}
.status-static {
  background: #e0f2fe;
  color: #075985;
}
.allowed-input {
  width: 120px;
  padding: 4px 6px;
  border: 1px solid #cbd5e1;
  border-radius: 4px;
  font-size: 12px;
}
.row-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.row-actions button {
  padding: 3px 8px;
  border: 1px solid #cbd5e1;
  border-radius: 4px;
  background: #fff;
  cursor: pointer;
  font-size: 12px;
}
.empty-hint {
  color: #94a3b8;
  text-align: center !important;
}
.uninstall-option {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-bottom: 14px;
  color: #475569;
  font-size: 12px;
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
  gap: 10px;
  width: min(640px, calc(100vw - 32px));
  padding: 18px;
  border-radius: 10px;
  background: #fff;
  box-shadow: 0 18px 48px rgba(15, 23, 42, 0.25);
}
.modal-card h3 {
  margin: 0;
  font-size: 15px;
}
.logs {
  max-height: 360px;
  margin: 0;
  padding: 10px;
  overflow: auto;
  border-radius: 6px;
  background: #0f172a;
  color: #e2e8f0;
  font-size: 12px;
  white-space: pre-wrap;
  word-break: break-all;
}
.form-error {
  margin: 0;
  color: #b91c1c;
  font-size: 12px;
}
.modal-actions {
  display: flex;
  justify-content: flex-end;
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
