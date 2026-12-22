<script setup lang="ts">
/**
 * 系统设置视图：
 * - 管理员：用户管理（创建/禁用/改角色/重置密码/删除）、文件根管理（新增/编辑/删除）、
 *   用户授权（选择用户 + 勾选根与 rw/ro 保存）；
 * - 普通用户：仅显示修改密码表单（校验当前密码）。
 */
import { computed, onMounted, reactive, ref, watch } from 'vue'
import ConfirmDialog from '../components/ConfirmDialog.vue'
import { useAuthStore } from '../stores/auth'
import { useNotificationsStore } from '../stores/notifications'
import {
  listUsers,
  createUser,
  updateUser,
  deleteUser,
  changePassword,
  type User,
} from '../api/users'
import { getSettings, updateSettings } from '../api/settings'
import {
  getFileRoots,
  createFileRoot,
  updateFileRoot,
  deleteFileRoot,
  setUserFileRoots,
  getUserFileRoots,
  type FileRoot,
  type RootGrant,
} from '../api/files'

/** 管理员页签键。 */
type AdminTab = 'users' | 'roots' | 'grants' | 'metrics'

const auth = useAuthStore()
const notifications = useNotificationsStore()

/** 是否管理员。 */
const isAdmin = computed(() => auth.user?.role === 'admin')
/** 当前管理员页签。 */
const activeTab = ref<AdminTab>('users')
/** 页内状态提示。 */
const statusMessage = ref('')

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

// ---------- 管理员数据加载 ----------

/** 用户列表。 */
const users = ref<User[]>([])
/** 文件根列表。 */
const roots = ref<FileRoot[]>([])
/** 用户列表加载错误。 */
const usersError = ref('')
/** 文件根加载错误。 */
const rootsError = ref('')

/** 加载用户列表。 */
async function loadUsers(): Promise<void> {
  try {
    users.value = await listUsers()
    usersError.value = ''
  } catch (err) {
    usersError.value = errorMessage(err)
  }
}

/** 确保每个根都有授权勾选状态（保留已有选择）。 */
function ensureGrantState(): void {
  for (const root of roots.value) {
    if (!grantState[root.id]) {
      grantState[root.id] = { checked: false, access: 'rw' }
    }
  }
}

/** 加载文件根列表。 */
async function loadRoots(): Promise<void> {
  try {
    roots.value = await getFileRoots()
    rootsError.value = ''
    ensureGrantState()
  } catch (err) {
    rootsError.value = errorMessage(err)
  }
}

// ---------- 用户管理 ----------

/** 创建用户表单状态。 */
const createForm = reactive({
  username: '',
  password: '',
  role: 'user',
})
/** 创建用户错误提示。 */
const createUserError = ref('')

/** 提交创建用户。 */
async function submitCreateUser(): Promise<void> {
  createUserError.value = ''
  const username = createForm.username.trim()
  if (!username || createForm.password.length < 8) {
    createUserError.value = '用户名必填，密码至少 8 位'
    return
  }
  try {
    await createUser({ username, password: createForm.password, role: createForm.role })
    createForm.username = ''
    createForm.password = ''
    createForm.role = 'user'
    setStatus('用户已创建')
    await loadUsers()
  } catch (err) {
    const msg = `创建用户失败：${errorMessage(err)}`
    createUserError.value = msg
    notifications.notify(msg)
  }
}

/** 切换用户禁用状态。 */
async function toggleDisabled(user: User): Promise<void> {
  try {
    await updateUser(user.id, { disabled: !user.disabled })
    setStatus(user.disabled ? `已启用 ${user.username}` : `已禁用 ${user.username}`)
    await loadUsers()
  } catch (err) {
    const msg = `更新用户失败：${errorMessage(err)}`
    setStatus(msg)
  }
}

/** 修改用户角色（来自下拉选择）。 */
async function onRoleChange(user: User, event: Event): Promise<void> {
  const role = (event.target as HTMLSelectElement).value
  try {
    await updateUser(user.id, { role })
    setStatus(`已更新 ${user.username} 的角色`)
    await loadUsers()
  } catch (err) {
    setStatus(`更新角色失败：${errorMessage(err)}`)
    await loadUsers()
  }
}

/** 待确认删除的用户。 */
const pendingDeleteUser = ref<User | null>(null)

/** 确认删除用户。 */
async function confirmDeleteUser(): Promise<void> {
  const user = pendingDeleteUser.value
  if (!user) return
  pendingDeleteUser.value = null
  try {
    await deleteUser(user.id)
    setStatus(`已删除用户 ${user.username}`)
    await loadUsers()
  } catch (err) {
    setStatus(`删除用户失败：${errorMessage(err)}`)
  }
}

// 重置密码弹窗。
/** 正在重置密码的用户；非空时显示弹窗。 */
const resetUser = ref<User | null>(null)
/** 重置密码输入值。 */
const resetPassword = ref('')
/** 重置密码错误提示。 */
const resetError = ref('')

/** 打开重置密码弹窗。 */
function openResetPassword(user: User): void {
  resetUser.value = user
  resetPassword.value = ''
  resetError.value = ''
}

/** 提交管理员重置密码（无需当前密码）。 */
async function submitResetPassword(): Promise<void> {
  const user = resetUser.value
  if (!user) return
  resetError.value = ''
  if (resetPassword.value.length < 8) {
    resetError.value = '新密码至少需要 8 位'
    return
  }
  try {
    await changePassword(user.id, { newPassword: resetPassword.value })
    resetUser.value = null
    resetPassword.value = ''
    setStatus(`已重置 ${user.username} 的密码`)
  } catch (err) {
    resetError.value = errorMessage(err)
    notifications.notify(`重置密码失败：${resetError.value}`)
  }
}

// ---------- 文件根管理 ----------

/** 新增文件根表单状态。 */
const createRootForm = reactive({ name: '', path: '' })
/** 新增文件根错误提示。 */
const createRootError = ref('')

/** 提交新增文件根。 */
async function submitCreateRoot(): Promise<void> {
  createRootError.value = ''
  const name = createRootForm.name.trim()
  const path = createRootForm.path.trim()
  if (!name || !path) {
    createRootError.value = '名称与路径均不能为空'
    return
  }
  try {
    await createFileRoot(name, path)
    createRootForm.name = ''
    createRootForm.path = ''
    setStatus('文件根已创建')
    await loadRoots()
  } catch (err) {
    const msg = `创建文件根失败：${errorMessage(err)}`
    createRootError.value = msg
    notifications.notify(msg)
  }
}

/** 正在编辑的文件根；非空时显示编辑弹窗。 */
const editRoot = ref<{ id: number; name: string; path: string } | null>(null)
/** 编辑文件根错误提示。 */
const editRootError = ref('')

/** 打开编辑文件根弹窗。 */
function openEditRoot(root: FileRoot): void {
  editRoot.value = { id: root.id, name: root.name, path: root.path }
  editRootError.value = ''
}

/** 提交编辑文件根。 */
async function saveEditRoot(): Promise<void> {
  const root = editRoot.value
  if (!root) return
  editRootError.value = ''
  if (!root.name.trim() || !root.path.trim()) {
    editRootError.value = '名称与路径均不能为空'
    return
  }
  try {
    await updateFileRoot(root.id, { name: root.name.trim(), path: root.path.trim() })
    editRoot.value = null
    setStatus('文件根已更新')
    await loadRoots()
  } catch (err) {
    editRootError.value = errorMessage(err)
    notifications.notify(`更新文件根失败：${editRootError.value}`)
  }
}

/** 待确认删除的文件根。 */
const pendingDeleteRoot = ref<FileRoot | null>(null)

/** 确认删除文件根。 */
async function confirmDeleteRoot(): Promise<void> {
  const root = pendingDeleteRoot.value
  if (!root) return
  pendingDeleteRoot.value = null
  try {
    await deleteFileRoot(root.id)
    setStatus(`已删除文件根 ${root.name}`)
    await loadRoots()
  } catch (err) {
    const msg = `删除文件根失败：${errorMessage(err)}`
    statusMessage.value = msg
    notifications.notify(msg)
  }
}

// ---------- 用户授权 ----------

/** 当前选择的授权用户 id；null 表示未选择。 */
const selectedGrantUser = ref<number | null>(null)
/** 每个根的勾选与权限状态。 */
const grantState = reactive<Record<number, { checked: boolean; access: 'rw' | 'ro' }>>({})
/** 授权保存错误提示。 */
const grantsError = ref('')

/** 重置全部根的勾选状态（切换用户时避免沿用上一个用户的授权）。 */
function resetGrantState(): void {
  for (const root of roots.value) {
    grantState[root.id] = { checked: false, access: 'rw' }
  }
}

// 选择用户变化时加载其现有授权并回填；切换或清空时先重置再加载。
watch(selectedGrantUser, async (userId) => {
  grantsError.value = ''
  resetGrantState()
  if (userId === null) return
  try {
    const grants = await getUserFileRoots(userId)
    for (const grant of grants) {
      grantState[grant.rootId] = {
        checked: true,
        access: grant.access === 'ro' ? 'ro' : 'rw',
      }
    }
  } catch (err) {
    grantsError.value = `加载用户授权失败：${errorMessage(err)}`
  }
})

/** 保存用户授权（覆盖式 PUT）。 */
async function saveGrants(): Promise<void> {
  grantsError.value = ''
  if (selectedGrantUser.value === null) {
    grantsError.value = '请选择用户'
    return
  }
  const grants: RootGrant[] = roots.value
    .filter((root) => grantState[root.id]?.checked)
    .map((root) => ({ rootId: root.id, access: grantState[root.id].access }))
  try {
    await setUserFileRoots(selectedGrantUser.value, grants)
    setStatus('用户授权已保存')
  } catch (err) {
    grantsError.value = errorMessage(err)
    notifications.notify(`保存授权失败：${grantsError.value}`)
  }
}

// ---------- 监控设置 ----------

/** 监控设置表单状态（采样间隔秒数、历史保留天数）。 */
const settingsForm = reactive({ interval: '2', retention: '7' })
/** 监控设置加载/保存错误提示。 */
const settingsError = ref('')

/** 加载监控设置项并回填表单。 */
async function loadMetricsSettings(): Promise<void> {
  try {
    const settings = await getSettings()
    settingsForm.interval = settings['metrics.sample_interval_seconds'] ?? '2'
    settingsForm.retention = settings['metrics.retention_days'] ?? '7'
    settingsError.value = ''
  } catch (err) {
    settingsError.value = `加载监控设置失败：${errorMessage(err)}`
  }
}

/** 保存监控设置项。 */
async function saveMetricsSettings(): Promise<void> {
  settingsError.value = ''
  const interval = Number(settingsForm.interval)
  const retention = Number(settingsForm.retention)
  if (!Number.isInteger(interval) || interval < 1 || interval > 5) {
    settingsError.value = '采样间隔需为 1～5 的整数秒'
    return
  }
  if (!Number.isInteger(retention) || retention < 1 || retention > 90) {
    settingsError.value = '保留天数需为 1～90 的整数'
    return
  }
  try {
    const updated = await updateSettings({
      'metrics.sample_interval_seconds': String(interval),
      'metrics.retention_days': String(retention),
    })
    settingsForm.interval = updated['metrics.sample_interval_seconds'] ?? String(interval)
    settingsForm.retention = updated['metrics.retention_days'] ?? String(retention)
    setStatus('监控设置已保存')
  } catch (err) {
    settingsError.value = `保存监控设置失败：${errorMessage(err)}`
    notifications.notify(settingsError.value)
  }
}

// ---------- 普通用户修改密码 ----------

/** 修改密码表单状态（仅普通用户）。 */
const changeForm = reactive({ currentPassword: '', newPassword: '' })
/** 修改密码错误提示。 */
const passwordError = ref('')

/** 提交修改密码（需要当前密码）。 */
async function submitChangePassword(): Promise<void> {
  passwordError.value = ''
  if (!auth.user) {
    passwordError.value = '未登录'
    return
  }
  if (!changeForm.currentPassword) {
    passwordError.value = '请输入当前密码'
    return
  }
  if (changeForm.newPassword.length < 8) {
    passwordError.value = '新密码至少需要 8 位'
    return
  }
  try {
    await changePassword(auth.user.id, {
      currentPassword: changeForm.currentPassword,
      newPassword: changeForm.newPassword,
    })
    changeForm.currentPassword = ''
    changeForm.newPassword = ''
    setStatus('密码已修改')
  } catch (err) {
    const msg = `修改密码失败：${errorMessage(err)}`
    passwordError.value = msg
    notifications.notify(msg)
  }
}

onMounted(async () => {
  if (!isAdmin.value) return
  await Promise.allSettled([loadUsers(), loadRoots(), loadMetricsSettings()])
})
</script>

<template>
  <section class="settings-view">
    <header class="settings-header">
      <h2>系统设置</h2>
    </header>
    <p v-if="statusMessage" class="settings-message" data-testid="settings-message">{{ statusMessage }}</p>

    <template v-if="isAdmin">
      <nav class="settings-tabs" aria-label="系统设置页签">
        <button
          type="button"
          class="settings-tab"
          :class="{ active: activeTab === 'users' }"
          data-testid="tab-users"
          @click="activeTab = 'users'"
        >
          用户管理
        </button>
        <button
          type="button"
          class="settings-tab"
          :class="{ active: activeTab === 'roots' }"
          data-testid="tab-roots"
          @click="activeTab = 'roots'"
        >
          文件根
        </button>
        <button
          type="button"
          class="settings-tab"
          :class="{ active: activeTab === 'grants' }"
          data-testid="tab-grants"
          @click="activeTab = 'grants'"
        >
          用户授权
        </button>
        <button
          type="button"
          class="settings-tab"
          :class="{ active: activeTab === 'metrics' }"
          data-testid="tab-metrics"
          @click="activeTab = 'metrics'"
        >
          监控设置
        </button>
      </nav>

      <!-- 用户管理 -->
      <section v-show="activeTab === 'users'" class="settings-panel" data-testid="panel-users">
        <div v-if="usersError" class="panel-error">加载用户失败：{{ usersError }}</div>
        <table class="data-table" data-testid="users-table">
          <thead>
            <tr>
              <th>用户名</th>
              <th>角色</th>
              <th>状态</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="user in users" :key="user.id" :data-testid="`user-row-${user.id}`">
              <td>{{ user.username }}</td>
              <td>
                <select :value="user.role" :data-testid="`role-select-${user.id}`" @change="onRoleChange(user, $event)">
                  <option value="admin">管理员</option>
                  <option value="user">普通用户</option>
                </select>
              </td>
              <td>{{ user.disabled ? '已禁用' : '启用中' }}</td>
              <td class="row-actions">
                <button type="button" :data-testid="`toggle-disabled-${user.id}`" @click="toggleDisabled(user)">
                  {{ user.disabled ? '启用' : '禁用' }}
                </button>
                <button type="button" :data-testid="`reset-password-${user.id}`" @click="openResetPassword(user)">
                  重置密码
                </button>
                <button type="button" :data-testid="`delete-user-${user.id}`" @click="pendingDeleteUser = user">
                  删除
                </button>
              </td>
            </tr>
            <tr v-if="users.length === 0">
              <td colspan="4" class="empty-hint">暂无用户</td>
            </tr>
          </tbody>
        </table>

        <form class="inline-form" data-testid="create-user-form" @submit.prevent="submitCreateUser">
          <h3>创建用户</h3>
          <div class="form-row">
            <label>
              用户名
              <input v-model="createForm.username" data-testid="new-username" autocomplete="off" />
            </label>
            <label>
              初始密码（至少 8 位）
              <input v-model="createForm.password" type="password" data-testid="new-password" autocomplete="new-password" />
            </label>
            <label>
              角色
              <select v-model="createForm.role" data-testid="new-role">
                <option value="user">普通用户</option>
                <option value="admin">管理员</option>
              </select>
            </label>
          </div>
          <p v-if="createUserError" class="form-error" data-testid="create-user-error">{{ createUserError }}</p>
          <button type="submit" class="btn-primary">创建用户</button>
        </form>
      </section>

      <!-- 文件根 -->
      <section v-show="activeTab === 'roots'" class="settings-panel" data-testid="panel-roots">
        <div v-if="rootsError" class="panel-error">加载文件根失败：{{ rootsError }}</div>
        <table class="data-table" data-testid="roots-table">
          <thead>
            <tr>
              <th>名称</th>
              <th>路径</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="root in roots" :key="root.id">
              <td>{{ root.name }}</td>
              <td>{{ root.path }}</td>
              <td class="row-actions">
                <button type="button" :data-testid="`edit-root-${root.id}`" @click="openEditRoot(root)">编辑</button>
                <button type="button" :data-testid="`delete-root-${root.id}`" @click="pendingDeleteRoot = root">
                  删除
                </button>
              </td>
            </tr>
            <tr v-if="roots.length === 0">
              <td colspan="3" class="empty-hint">暂无文件根</td>
            </tr>
          </tbody>
        </table>

        <form class="inline-form" data-testid="create-root-form" @submit.prevent="submitCreateRoot">
          <h3>新增文件根</h3>
          <div class="form-row">
            <label>
              名称
              <input v-model="createRootForm.name" data-testid="root-name-input" />
            </label>
            <label>
              绝对路径
              <input v-model="createRootForm.path" data-testid="root-path-input" placeholder="/srv/files" />
            </label>
          </div>
          <p v-if="createRootError" class="form-error" data-testid="create-root-error">{{ createRootError }}</p>
          <button type="submit" class="btn-primary">新增文件根</button>
        </form>
      </section>

      <!-- 用户授权 -->
      <section v-show="activeTab === 'grants'" class="settings-panel" data-testid="panel-grants">
        <div class="inline-form">
          <label>
            选择用户
            <select v-model="selectedGrantUser" data-testid="grant-user-select">
              <option :value="null">请选择用户</option>
              <option v-for="user in users" :key="user.id" :value="user.id">{{ user.username }}</option>
            </select>
          </label>
          <div v-for="root in roots" :key="root.id" class="grant-row">
            <label class="grant-check">
              <input
                v-model="grantState[root.id].checked"
                type="checkbox"
                :data-testid="`grant-root-${root.id}`"
              />
              {{ root.name }}（{{ root.path }}）
            </label>
            <select v-model="grantState[root.id].access" :data-testid="`grant-access-${root.id}`">
              <option value="rw">读写</option>
              <option value="ro">只读</option>
            </select>
          </div>
          <p v-if="roots.length === 0" class="empty-hint">请先创建文件根</p>
          <p v-if="grantsError" class="form-error">{{ grantsError }}</p>
          <button type="button" class="btn-primary" data-testid="grant-save" @click="saveGrants">保存授权</button>
        </div>
      </section>

      <!-- 监控设置 -->
      <section v-show="activeTab === 'metrics'" class="settings-panel" data-testid="panel-metrics">
        <form class="inline-form" data-testid="metrics-settings-form" @submit.prevent="saveMetricsSettings">
          <h3>状态监控设置</h3>
          <div class="form-row">
            <label>
              采样间隔（秒，1～5）
              <input v-model="settingsForm.interval" type="number" min="1" max="5" data-testid="settings-interval" />
            </label>
            <label>
              历史保留天数（1～90）
              <input v-model="settingsForm.retention" type="number" min="1" max="90" data-testid="settings-retention" />
            </label>
          </div>
          <p v-if="settingsError" class="form-error" data-testid="settings-error">{{ settingsError }}</p>
          <button type="button" class="btn-primary" data-testid="settings-save" @click="saveMetricsSettings">保存设置</button>
        </form>
      </section>

      <!-- 重置密码弹窗 -->
      <div v-if="resetUser" class="modal-overlay">
        <div class="modal-card" data-testid="password-dialog">
          <h3>重置密码：{{ resetUser.username }}</h3>
          <input
            v-model="resetPassword"
            type="password"
            data-testid="new-password-input"
            placeholder="新密码（至少 8 位）"
            autocomplete="new-password"
          />
          <p v-if="resetError" class="form-error">{{ resetError }}</p>
          <div class="modal-actions">
            <button type="button" @click="resetUser = null">取消</button>
            <button type="button" class="btn-primary" data-testid="password-submit" @click="submitResetPassword">
              确定
            </button>
          </div>
        </div>
      </div>

      <!-- 编辑文件根弹窗 -->
      <div v-if="editRoot" class="modal-overlay">
        <div class="modal-card" data-testid="edit-root-dialog">
          <h3>编辑文件根</h3>
          <label>
            名称
            <input v-model="editRoot.name" data-testid="edit-root-name" />
          </label>
          <label>
            路径
            <input v-model="editRoot.path" data-testid="edit-root-path" />
          </label>
          <p v-if="editRootError" class="form-error">{{ editRootError }}</p>
          <div class="modal-actions">
            <button type="button" @click="editRoot = null">取消</button>
            <button type="button" class="btn-primary" @click="saveEditRoot">保存</button>
          </div>
        </div>
      </div>

      <ConfirmDialog
        v-if="pendingDeleteUser"
        title="删除用户"
        :message="`确认删除用户 ${pendingDeleteUser.username}？`"
        confirm-text="删除"
        @confirm="confirmDeleteUser"
        @cancel="pendingDeleteUser = null"
      />
      <ConfirmDialog
        v-if="pendingDeleteRoot"
        title="删除文件根"
        :message="`确认删除文件根 ${pendingDeleteRoot.name}（${pendingDeleteRoot.path}）？不会删除磁盘文件。`"
        confirm-text="删除"
        @confirm="confirmDeleteRoot"
        @cancel="pendingDeleteRoot = null"
      />
    </template>

    <!-- 普通用户：仅修改密码 -->
    <form
      v-else
      class="inline-form change-password"
      data-testid="change-password-form"
      @submit.prevent="submitChangePassword"
    >
      <h3>修改密码</h3>
      <label>
        当前密码
        <input
          v-model="changeForm.currentPassword"
          type="password"
          data-testid="current-password"
          autocomplete="current-password"
        />
      </label>
      <label>
        新密码（至少 8 位）
        <input
          v-model="changeForm.newPassword"
          type="password"
          data-testid="change-new-password"
          autocomplete="new-password"
        />
      </label>
      <p v-if="passwordError" class="form-error" data-testid="password-error">{{ passwordError }}</p>
      <button type="submit" class="btn-primary">保存新密码</button>
    </form>
  </section>
</template>

<style scoped>
.settings-view {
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
.settings-header h2 {
  margin: 0;
  font-size: 16px;
}
.settings-message {
  margin: 0;
  padding: 8px 10px;
  border-radius: 6px;
  background: #ecfdf5;
  color: #047857;
  font-size: 12px;
}
.settings-tabs {
  display: flex;
  gap: 6px;
  border-bottom: 1px solid #e2e8f0;
  padding-bottom: 8px;
}
.settings-tab {
  padding: 6px 12px;
  border: 1px solid transparent;
  border-radius: 6px;
  background: transparent;
  color: #475569;
  cursor: pointer;
  font-size: 13px;
}
.settings-tab.active {
  background: #eff6ff;
  border-color: #93c5fd;
  color: #1d4ed8;
  font-weight: 600;
}
.settings-panel {
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.panel-error {
  padding: 8px 10px;
  border-radius: 6px;
  background: #fef2f2;
  color: #b91c1c;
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
.inline-form {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 12px;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  background: #f8fafc;
}
.inline-form h3 {
  margin: 0;
  font-size: 13px;
}
.form-row {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
}
.inline-form label,
.modal-card label {
  display: flex;
  flex-direction: column;
  gap: 4px;
  color: #475569;
  font-size: 12px;
}
.inline-form input,
.inline-form select,
.modal-card input {
  padding: 5px 8px;
  border: 1px solid #cbd5e1;
  border-radius: 5px;
  font-size: 13px;
  font-family: inherit;
}
.grant-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}
.grant-check {
  flex-direction: row !important;
  align-items: center;
  gap: 6px !important;
  color: #0f172a !important;
}
.form-error {
  margin: 0;
  color: #b91c1c;
  font-size: 12px;
}
.btn-primary {
  align-self: flex-start;
  padding: 6px 14px;
  border: none;
  border-radius: 6px;
  background: #2563eb;
  color: #fff;
  cursor: pointer;
  font-size: 13px;
}
.empty-hint {
  color: #94a3b8;
  text-align: center !important;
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
  width: min(380px, calc(100vw - 32px));
  padding: 18px;
  border-radius: 10px;
  background: #fff;
  box-shadow: 0 18px 48px rgba(15, 23, 42, 0.25);
}
.modal-card h3 {
  margin: 0;
  font-size: 15px;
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
.modal-actions .btn-primary {
  border-color: #2563eb;
  background: #2563eb;
}
.change-password {
  max-width: 360px;
}
</style>
