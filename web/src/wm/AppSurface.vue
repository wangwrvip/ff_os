<script setup lang="ts">
/**
 * iframe 应用承载组件（AppSurface）：
 * - 以 sandbox 属性加载统一网关下的应用页面；
 * - iframe 加载完成后发送 osdir:context（用户、主题、语言、appId）；
 * - 监听该 iframe 的 postMessage，仅转发来源匹配的消息给 Host Bridge 处理器。
 */
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { useAuthStore } from '../stores/auth'
import { useNotificationsStore } from '../stores/notifications'
import { useWindowStore } from './windowStore'
import { handleAppMessage, VERSION, type HostBridgeMessage } from './protocol'

const props = defineProps<{
  /** iframe 应用的 manifest id。 */
  appId: string
  /** 应用入口 URL（统一网关地址，例如 /apps/hello/）。 */
  url: string
}>()

const auth = useAuthStore()
const wm = useWindowStore()
const notifications = useNotificationsStore()

/** iframe 元素引用，用于获取 contentWindow 与在加载后发送上下文。 */
const frame = ref<HTMLIFrameElement | null>(null)

/** iframe 加载完成后向应用注入上下文消息（目标 origin 由 sandbox/网关同源策略约束，使用 '*'）。 */
function sendContext(): void {
  const context: HostBridgeMessage = {
    type: 'osdir:context',
    v: VERSION,
    appId: props.appId,
    user: { name: auth.user?.username ?? '', role: auth.user?.role ?? '' },
    theme: 'light',
    locale: 'zh-CN',
  }
  frame.value?.contentWindow?.postMessage(context, '*')
}

/**
 * 监听全局 message 事件：仅当来源是当前 iframe 的 contentWindow 时才处理，
 * 防止桌面其他子页面/窗口伪造 Host Bridge 消息。
 */
function onMessage(event: MessageEvent): void {
  const source = frame.value?.contentWindow ?? null
  if (!source) return
  handleAppMessage(source, event, wm, (text) => notifications.notify(text))
}

onMounted(() => {
  window.addEventListener('message', onMessage)
})

onBeforeUnmount(() => {
  window.removeEventListener('message', onMessage)
})
</script>

<template>
  <!-- 受信应用与宿主同源；sandbox 限制权限类别，但同源脚本仍受信任（见设计文档信任边界）。 -->
  <iframe
    ref="frame"
    class="app-surface-frame"
    :src="url"
    :title="appId"
    :data-testid="`app-iframe-${appId}`"
    sandbox="allow-scripts allow-same-origin allow-forms allow-downloads"
    @load="sendContext"
  />
</template>

<style scoped>
.app-surface-frame {
  display: block;
  width: 100%;
  height: 100%;
  border: 0;
  background: #fff;
}
</style>
