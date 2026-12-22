<script setup lang="ts">
/**
 * 设备管理视图：概览、存储、网络、传感器、外设五个页签。
 * - 加载时并行请求各块数据，单块失败只影响对应页签的错误提示；
 * - 仅管理员可见挂载/卸载按钮与网络配置表单；
 * - 所有变更操作前使用 ConfirmDialog 确认，结果通过通知与页内提示反馈。
 */
import { computed, onMounted, reactive, ref } from 'vue'
import ConfirmDialog from '../components/ConfirmDialog.vue'
import { useAuthStore } from '../stores/auth'
import { useNotificationsStore } from '../stores/notifications'
import { formatBytes, formatUptime } from '../utils/format'
import {
  getDeviceInfo,
  getStorage,
  mountStorage,
  unmountStorage,
  getNetwork,
  updateNetwork,
  getSensors,
  getPeripherals,
  type Peripherals,
  type NetworkConfig,
  type NetworkInfo,
  type SensorReading,
  type StorageDevice,
  type SystemInfo,
} from '../api/device'

/** 页签键类型。 */
type TabKey = 'overview' | 'storage' | 'network' | 'sensors' | 'peripherals'

/** 页签定义（顺序即展示顺序）。 */
const tabs: Array<{ key: TabKey; label: string }> = [
  { key: 'overview', label: '概览' },
  { key: 'storage', label: '存储' },
  { key: 'network', label: '网络' },
  { key: 'sensors', label: '传感器' },
  { key: 'peripherals', label: '外设' },
]

const auth = useAuthStore()
const notifications = useNotificationsStore()

/** 当前是否管理员（决定写操作入口可见性）。 */
const isAdmin = computed(() => auth.user?.role === 'admin')

/** 当前激活页签。 */
const activeTab = ref<TabKey>('overview')
/** 首次加载中标记。 */
const loading = ref(true)
/** 页内最近一次操作结果提示。 */
const statusMessage = ref('')

// 各数据块状态。
const info = ref<SystemInfo | null>(null)
const devices = ref<StorageDevice[]>([])
const network = ref<NetworkInfo | null>(null)
const sensors = ref<SensorReading[]>([])
const peripherals = ref<Peripherals | null>(null)

// 每个块独立的错误信息（key 与页签对应）。
const errors = reactive<Record<TabKey, string>>({
  overview: '',
  storage: '',
  network: '',
  sensors: '',
  peripherals: '',
})

/** 把未知异常转成可展示文案。 */
function errorMessage(err: unknown): string {
  if (err instanceof Error && err.message) return err.message
  return String(err)
}

// ---------- 数据加载 ----------

/** 加载系统信息。 */
async function loadInfo(): Promise<void> {
  try {
    info.value = await getDeviceInfo()
    errors.overview = ''
  } catch (err) {
    errors.overview = errorMessage(err)
  }
}

/** 加载存储设备。 */
async function loadStorage(): Promise<void> {
  try {
    devices.value = await getStorage()
    errors.storage = ''
  } catch (err) {
    errors.storage = errorMessage(err)
  }
}

/** 同步网络表单默认接口（保留用户已选择且仍存在的接口）。 */
function syncNetworkForm(): void {
  const list = network.value?.interfaces ?? []
  if (list.length === 0) return
  if (!networkForm.iface || !list.some((iface) => iface.name === networkForm.iface)) {
    networkForm.iface = list[0].name
  }
}

/** 加载网络信息。 */
async function loadNetwork(): Promise<void> {
  try {
    network.value = await getNetwork()
    errors.network = ''
    syncNetworkForm()
  } catch (err) {
    errors.network = errorMessage(err)
  }
}

/** 加载传感器数据。 */
async function loadSensors(): Promise<void> {
  try {
    sensors.value = await getSensors()
    errors.sensors = ''
  } catch (err) {
    errors.sensors = errorMessage(err)
  }
}

/** 加载外设列表。 */
async function loadPeripherals(): Promise<void> {
  try {
    peripherals.value = await getPeripherals()
    errors.peripherals = ''
  } catch (err) {
    errors.peripherals = errorMessage(err)
  }
}

/** 并行加载全部数据块（单块失败不阻塞其他块）。 */
async function loadAll(): Promise<void> {
  loading.value = true
  await Promise.allSettled([loadInfo(), loadStorage(), loadNetwork(), loadSensors(), loadPeripherals()])
  loading.value = false
}

// ---------- 存储挂载/卸载 ----------

/** 待卸载的挂载点；非空时显示确认对话框。 */
const pendingUnmount = ref<string | null>(null)
/** 待挂载的设备；非空时显示带挂载点输入的确认对话框。 */
const pendingMount = ref<StorageDevice | null>(null)
/** 挂载点输入值（默认 /mnt/<设备 basename>）。 */
const mountpointInput = ref('')

/** 设备对应的 /dev 路径（缺失 path 时回退 /dev/<name>）。 */
function devicePath(dev: StorageDevice): string {
  return dev.path || `/dev/${dev.name}`
}

/** 是否已挂载到真实路径（" [SWAP]" 等伪挂载点视为未挂载）。 */
function isMounted(dev: StorageDevice): boolean {
  return dev.mountpoint.startsWith('/')
}

/** 点击挂载：设置默认挂载点并打开确认对话框。 */
function requestMount(dev: StorageDevice): void {
  const base = dev.name.split('/').pop() || dev.name
  mountpointInput.value = `/mnt/${base}`
  pendingMount.value = dev
}

/** 点击卸载：记录挂载点并打开确认对话框。 */
function requestUnmount(dev: StorageDevice): void {
  if (!isMounted(dev)) return
  pendingUnmount.value = dev.mountpoint
}

/** 确认挂载：调用后端并刷新存储列表。 */
async function confirmMount(): Promise<void> {
  const dev = pendingMount.value
  if (!dev) return
  const mountpoint = mountpointInput.value.trim()
  if (!mountpoint) {
    statusMessage.value = '挂载点不能为空'
    return
  }
  try {
    await mountStorage(devicePath(dev), mountpoint)
    pendingMount.value = null
    const msg = `已挂载 ${mountpoint}`
    statusMessage.value = msg
    notifications.notify(msg)
    await loadStorage()
  } catch (err) {
    const msg = `挂载失败：${errorMessage(err)}`
    statusMessage.value = msg
    notifications.notify(msg)
  }
}

/** 确认卸载：调用后端并刷新存储列表。 */
async function confirmUnmount(): Promise<void> {
  const mountpoint = pendingUnmount.value
  if (!mountpoint) return
  try {
    await unmountStorage(mountpoint)
    pendingUnmount.value = null
    const msg = `已卸载 ${mountpoint}`
    statusMessage.value = msg
    notifications.notify(msg)
    await loadStorage()
  } catch (err) {
    const msg = `卸载失败：${errorMessage(err)}`
    statusMessage.value = msg
    notifications.notify(msg)
  }
}

// ---------- 网络配置表单 ----------

/** 网络配置表单状态（仅管理员可见）。 */
const networkForm = reactive<{
  iface: string
  mode: 'dhcp' | 'static'
  address: string
  gateway: string
  dns: string
}>({
  iface: '',
  mode: 'dhcp',
  address: '',
  gateway: '',
  dns: '',
})

/** 表单校验错误提示。 */
const networkError = ref('')
/** 是否正在提交网络配置。 */
const networkSaving = ref(false)

/** 校验 IPv4 点分十进制地址。 */
function isValidIPv4(value: string): boolean {
  const parts = value.trim().split('.')
  if (parts.length !== 4) return false
  return parts.every((part) => /^\d{1,3}$/.test(part) && Number(part) >= 0 && Number(part) <= 255)
}

/** 校验 IPv4 地址或带 /0-32 前缀的 CIDR 写法。 */
function isValidIPv4CIDR(value: string): boolean {
  const segments = value.trim().split('/')
  if (segments.length > 2) return false
  if (!isValidIPv4(segments[0])) return false
  if (segments.length === 2) {
    if (!/^\d{1,2}$/.test(segments[1])) return false
    const prefix = Number(segments[1])
    if (prefix < 0 || prefix > 32) return false
  }
  return true
}

/** 解析 DNS 输入：支持换行或逗号分隔，过滤空项。 */
function parseDNS(input: string): string[] {
  return input
    .split(/[\n,]+/)
    .map((item) => item.trim())
    .filter((item) => item.length > 0)
}

/** 提交网络配置：前端先做基础格式校验，最终以后端校验为准。 */
async function submitNetwork(): Promise<void> {
  networkError.value = ''
  if (!networkForm.iface) {
    networkError.value = '请选择网络接口'
    return
  }
  const cfg: NetworkConfig = { mode: networkForm.mode }
  if (networkForm.mode === 'static') {
    const address = networkForm.address.trim()
    if (!isValidIPv4CIDR(address)) {
      networkError.value = '静态模式需要合法的 IPv4 地址（例如 203.0.113.10/24）'
      return
    }
    cfg.address = address
    const gateway = networkForm.gateway.trim()
    if (gateway) {
      if (!isValidIPv4(gateway)) {
        networkError.value = '网关必须是合法的 IPv4 地址'
        return
      }
      cfg.gateway = gateway
    }
    const dns = parseDNS(networkForm.dns)
    if (dns.length > 0) cfg.dns = dns
  }
  networkSaving.value = true
  try {
    await updateNetwork(networkForm.iface, cfg)
    const msg = '网络配置已保存'
    statusMessage.value = msg
    notifications.notify(msg)
    await loadNetwork()
  } catch (err) {
    const msg = `网络配置保存失败：${errorMessage(err)}`
    networkError.value = msg
    notifications.notify(msg)
  } finally {
    networkSaving.value = false
  }
}

// ---------- 展示辅助 ----------

/** 传感器单位显示符号。 */
function sensorUnit(unit: string): string {
  switch (unit) {
    case 'celsius':
      return '°C'
    case 'rpm':
      return 'rpm'
    case 'volt':
      return 'V'
    default:
      return unit
  }
}

/** 传感器类别显示名。 */
function sensorKind(kind: string): string {
  switch (kind) {
    case 'temperature':
      return '温度'
    case 'fan':
      return '风扇'
    case 'voltage':
      return '电压'
    default:
      return kind
  }
}

onMounted(() => {
  void loadAll()
})
</script>

<template>
  <section class="device-view">
    <header class="device-header">
      <h2>设备管理</h2>
      <span v-if="loading" class="device-loading">加载中…</span>
    </header>

    <nav class="device-tabs" aria-label="设备管理页签">
      <button
        v-for="tab in tabs"
        :key="tab.key"
        type="button"
        class="device-tab"
        :class="{ active: activeTab === tab.key }"
        :data-testid="`tab-${tab.key}`"
        @click="activeTab = tab.key"
      >
        {{ tab.label }}
      </button>
    </nav>

    <p v-if="statusMessage" class="device-message" data-testid="device-message">{{ statusMessage }}</p>

    <!-- 概览 -->
    <section v-show="activeTab === 'overview'" class="device-panel" data-testid="panel-overview">
      <div v-if="errors.overview" class="panel-error" data-testid="error-overview">
        加载失败：{{ errors.overview }}
      </div>
      <dl v-else-if="info" class="info-grid">
        <div class="info-card"><dt>主机名</dt><dd data-testid="info-hostname">{{ info.hostname }}</dd></div>
        <div class="info-card"><dt>操作系统</dt><dd>{{ info.osName }} {{ info.osVersion }}</dd></div>
        <div class="info-card"><dt>内核</dt><dd data-testid="info-kernel">{{ info.kernel }}</dd></div>
        <div class="info-card"><dt>架构</dt><dd>{{ info.arch }}</dd></div>
        <div class="info-card"><dt>CPU</dt><dd data-testid="info-cpu">{{ info.cpuModel }}</dd></div>
        <div class="info-card"><dt>CPU 核数</dt><dd>{{ info.cpuCores }}</dd></div>
        <div class="info-card"><dt>内存总量</dt><dd>{{ formatBytes(info.memTotal) }}</dd></div>
        <div class="info-card"><dt>运行时长</dt><dd>{{ formatUptime(info.uptimeSec) }}</dd></div>
        <div class="info-card"><dt>序列号</dt><dd>{{ info.serial || '-' }}</dd></div>
      </dl>
      <p v-else class="empty-hint">暂无数据</p>
    </section>

    <!-- 存储 -->
    <section v-show="activeTab === 'storage'" class="device-panel" data-testid="panel-storage">
      <div v-if="errors.storage" class="panel-error" data-testid="error-storage">
        加载失败：{{ errors.storage }}
      </div>
      <template v-else>
        <table class="data-table" data-testid="storage-table">
          <thead>
            <tr>
              <th>设备</th>
              <th>类型</th>
              <th>文件系统</th>
              <th>容量</th>
              <th>挂载点</th>
              <th>使用率</th>
              <th v-if="isAdmin">操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="dev in devices" :key="dev.path || dev.name">
              <td>{{ dev.name }}</td>
              <td>{{ dev.type }}</td>
              <td>{{ dev.fstype || '-' }}</td>
              <td>{{ formatBytes(dev.size) }}</td>
              <td>{{ dev.mountpoint || '-' }}</td>
              <td>{{ dev.usagePercent }}%</td>
              <td v-if="isAdmin">
                <button
                  v-if="isMounted(dev)"
                  type="button"
                  class="btn-small"
                  :data-testid="`unmount-${dev.name}`"
                  @click="requestUnmount(dev)"
                >
                  卸载
                </button>
                <button
                  v-else
                  type="button"
                  class="btn-small"
                  :data-testid="`mount-${dev.name}`"
                  @click="requestMount(dev)"
                >
                  挂载
                </button>
              </td>
            </tr>
            <tr v-if="devices.length === 0">
              <td :colspan="isAdmin ? 7 : 6" class="empty-hint">暂无存储设备</td>
            </tr>
          </tbody>
        </table>
      </template>
    </section>

    <!-- 网络 -->
    <section v-show="activeTab === 'network'" class="device-panel" data-testid="panel-network">
      <div v-if="errors.network" class="panel-error" data-testid="error-network">
        加载失败：{{ errors.network }}
      </div>
      <template v-else-if="network">
        <p class="network-summary">
          网关：{{ network.gateway || '-' }} ｜ DNS：{{ network.dns.join(', ') || '-' }}
        </p>
        <table class="data-table" data-testid="network-table">
          <thead>
            <tr>
              <th>网卡</th>
              <th>MAC</th>
              <th>状态</th>
              <th>IPv4</th>
              <th>IPv6</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="iface in network.interfaces" :key="iface.name">
              <td>{{ iface.name }}</td>
              <td>{{ iface.mac || '-' }}</td>
              <td>{{ iface.up ? '已连接' : '未连接' }}</td>
              <td>{{ iface.ipv4.join(', ') || '-' }}</td>
              <td>{{ iface.ipv6.join(', ') || '-' }}</td>
            </tr>
            <tr v-if="network.interfaces.length === 0">
              <td colspan="5" class="empty-hint">未检测到网卡</td>
            </tr>
          </tbody>
        </table>

        <!-- 仅管理员可编辑网络配置 -->
        <form v-if="isAdmin" class="network-form" data-testid="network-form" @submit.prevent="submitNetwork">
          <h3>IPv4 配置</h3>
          <div class="form-row">
            <label>
              接口
              <select v-model="networkForm.iface" data-testid="network-iface">
                <option v-for="iface in network.interfaces" :key="iface.name" :value="iface.name">
                  {{ iface.name }}
                </option>
              </select>
            </label>
            <label>
              模式
              <select v-model="networkForm.mode" data-testid="network-mode">
                <option value="dhcp">DHCP</option>
                <option value="static">静态 IP</option>
              </select>
            </label>
          </div>
          <div v-if="networkForm.mode === 'static'" class="form-row static-fields">
            <label>
              地址（IP/前缀，例如 203.0.113.10/24）
              <input v-model="networkForm.address" data-testid="network-address" />
            </label>
            <label>
              网关
              <input v-model="networkForm.gateway" data-testid="network-gateway" />
            </label>
            <label>
              DNS（每行一个或逗号分隔）
              <textarea v-model="networkForm.dns" rows="2" data-testid="network-dns" />
            </label>
          </div>
          <p v-if="networkError" class="network-error" data-testid="network-error">{{ networkError }}</p>
          <button type="submit" class="btn-primary" :disabled="networkSaving">
            {{ networkSaving ? '保存中…' : '保存网络配置' }}
          </button>
        </form>
      </template>
      <p v-else class="empty-hint">暂无数据</p>
    </section>

    <!-- 传感器 -->
    <section v-show="activeTab === 'sensors'" class="device-panel" data-testid="panel-sensors">
      <div v-if="errors.sensors" class="panel-error" data-testid="error-sensors">
        加载失败：{{ errors.sensors }}
      </div>
      <template v-else>
        <table class="data-table" data-testid="sensors-table">
          <thead>
            <tr>
              <th>名称</th>
              <th>类别</th>
              <th>读数</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="item in sensors" :key="`${item.kind}-${item.name}`">
              <td>{{ item.name }}</td>
              <td>{{ sensorKind(item.kind) }}</td>
              <td>{{ item.value.toFixed(1) }} {{ sensorUnit(item.unit) }}</td>
            </tr>
            <tr v-if="sensors.length === 0">
              <td colspan="3" class="empty-hint">暂无传感器数据</td>
            </tr>
          </tbody>
        </table>
      </template>
    </section>

    <!-- 外设 -->
    <section v-show="activeTab === 'peripherals'" class="device-panel" data-testid="panel-peripherals">
      <div v-if="errors.peripherals" class="panel-error" data-testid="error-peripherals">
        加载失败：{{ errors.peripherals }}
      </div>
      <template v-else-if="peripherals">
        <h3>USB 设备</h3>
        <table class="data-table" data-testid="usb-table">
          <thead>
            <tr>
              <th>总线/地址</th>
              <th>厂商:产品</th>
              <th>产品</th>
              <th>厂商名</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="usb in peripherals.usb" :key="`${usb.bus}-${usb.address}-${usb.vendorId}-${usb.productId}`">
              <td>{{ usb.bus }}:{{ usb.address }}</td>
              <td>{{ usb.vendorId }}:{{ usb.productId }}</td>
              <td>{{ usb.product || '-' }}</td>
              <td>{{ usb.manufacturer || '-' }}</td>
            </tr>
            <tr v-if="peripherals.usb.length === 0">
              <td colspan="4" class="empty-hint">暂无 USB 设备</td>
            </tr>
          </tbody>
        </table>
        <h3>串口设备</h3>
        <table class="data-table" data-testid="serial-table">
          <thead>
            <tr>
              <th>名称</th>
              <th>设备路径</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="serial in peripherals.serial" :key="serial.name">
              <td>{{ serial.name }}</td>
              <td>{{ serial.path }}</td>
            </tr>
            <tr v-if="peripherals.serial.length === 0">
              <td colspan="2" class="empty-hint">暂无串口设备</td>
            </tr>
          </tbody>
        </table>
      </template>
      <p v-else class="empty-hint">暂无数据</p>
    </section>

    <!-- 挂载确认（带挂载点输入） -->
    <ConfirmDialog
      v-if="pendingMount"
      title="挂载设备"
      :message="`将挂载 ${devicePath(pendingMount)}，请确认挂载点：`"
      confirm-text="挂载"
      @confirm="confirmMount"
      @cancel="pendingMount = null"
    >
      <label class="mount-field">
        挂载点
        <input v-model="mountpointInput" data-testid="mountpoint-input" />
      </label>
    </ConfirmDialog>

    <!-- 卸载确认 -->
    <ConfirmDialog
      v-if="pendingUnmount"
      title="卸载设备"
      :message="`确认卸载 ${pendingUnmount}？`"
      confirm-text="卸载"
      @confirm="confirmUnmount"
      @cancel="pendingUnmount = null"
    />
  </section>
</template>

<style scoped>
.device-view {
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
.device-header {
  display: flex;
  align-items: center;
  gap: 12px;
}
.device-header h2 {
  margin: 0;
  font-size: 16px;
}
.device-loading {
  color: #64748b;
  font-size: 12px;
}
.device-tabs {
  display: flex;
  gap: 6px;
  border-bottom: 1px solid #e2e8f0;
  padding-bottom: 8px;
}
.device-tab {
  padding: 6px 12px;
  border: 1px solid transparent;
  border-radius: 6px;
  background: transparent;
  color: #475569;
  cursor: pointer;
  font-size: 13px;
}
.device-tab.active {
  background: #eff6ff;
  border-color: #93c5fd;
  color: #1d4ed8;
  font-weight: 600;
}
.device-message {
  margin: 0;
  padding: 8px 10px;
  border-radius: 6px;
  background: #ecfdf5;
  color: #047857;
  font-size: 12px;
}
.device-panel {
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.panel-error {
  padding: 10px;
  border-radius: 6px;
  background: #fef2f2;
  color: #b91c1c;
  font-size: 13px;
}
.info-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(190px, 1fr));
  gap: 10px;
  margin: 0;
}
.info-card {
  padding: 10px;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  background: #f8fafc;
}
.info-card dt {
  color: #64748b;
  font-size: 11px;
  margin-bottom: 4px;
}
.info-card dd {
  margin: 0;
  font-size: 13px;
  font-weight: 600;
  word-break: break-all;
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
  vertical-align: top;
}
.data-table th {
  color: #64748b;
  font-size: 12px;
  font-weight: 600;
}
.empty-hint {
  color: #94a3b8;
  text-align: center;
}
.btn-small {
  padding: 4px 10px;
  border: 1px solid #cbd5e1;
  border-radius: 5px;
  background: #fff;
  color: #0f172a;
  cursor: pointer;
  font-size: 12px;
}
.btn-small:hover {
  background: #f1f5f9;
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
.btn-primary:disabled {
  opacity: 0.6;
  cursor: default;
}
.network-summary {
  margin: 0;
  color: #475569;
}
.network-form {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 12px;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  background: #f8fafc;
}
.network-form h3 {
  margin: 0;
  font-size: 13px;
}
.form-row {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
}
.network-form label,
.mount-field {
  display: flex;
  flex-direction: column;
  gap: 4px;
  color: #475569;
  font-size: 12px;
}
.network-form input,
.network-form select,
.network-form textarea,
.mount-field input {
  padding: 5px 8px;
  border: 1px solid #cbd5e1;
  border-radius: 5px;
  font-size: 13px;
  font-family: inherit;
}
.static-fields {
  flex-direction: column;
}
.network-error {
  margin: 0;
  color: #b91c1c;
  font-size: 12px;
}
.mount-field {
  margin-bottom: 14px;
}
</style>
