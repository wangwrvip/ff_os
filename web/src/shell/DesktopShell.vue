<script setup lang="ts">
/**
 * 桌面外壳组件：桌面图标区、窗口层、开始菜单、任务栏与通知中心。
 * 窗口统一由 windowStore 管理；native 应用渲染 Vue 组件，iframe 应用由 AppSurface 加载。
 */
import { computed, onMounted, ref, type Component } from 'vue'
import { useAuthStore } from '../stores/auth'
import { useWindowStore } from '../wm/windowStore'
import { getApps, isInternalAppEnabled, type AppDef } from '../apps/registry'
import { getIframeAppDef, useAppsStore } from '../stores/apps'
import WindowFrame from '../wm/WindowFrame.vue'
import AppSurface from '../wm/AppSurface.vue'
import Taskbar from './Taskbar.vue'
import AppIcon from '../components/AppIcon.vue'
import StartMenu from './StartMenu.vue'
import NotificationCenter from './NotificationCenter.vue'

const auth = useAuthStore()
const wm = useWindowStore()
const appsStore = useAppsStore()

/** 开始菜单是否展开。 */
const startOpen = ref(false)

/** 当前角色可见应用列表：内置应用（按 adminOnly 过滤）+ 后端返回的已安装应用。 */
const apps = computed<AppDef[]>(() =>
  getApps(
    auth.user?.role ?? 'user',
    appsStore.apps.map((app) => getIframeAppDef(app)),
  ),
)

/** 根据 appId 查找应用定义。 */
function appFor(appId: string): AppDef | undefined {
  return apps.value.find((app) => app.id === appId)
}

/** 查找窗口对应的原生组件（iframe 应用返回 undefined）。 */
function componentFor(appId: string): Component | undefined {
  return appFor(appId)?.component
}

/** 打开应用窗口并收起开始菜单；entry.type=url 的应用在新标签页打开。 */
function openApp(app: AppDef): void {
  if (app.kind === 'url') {
    if (app.url) window.open(app.url, '_blank', 'noopener,noreferrer')
    startOpen.value = false
    return
  }
  wm.open(app)
  startOpen.value = false
}

/** 切换开始菜单展开状态。 */
function toggleStart(): void {
  startOpen.value = !startOpen.value
}

/** 从窗口 appId 提取 manifest id（iframe 应用窗口使用 "app:" 前缀）。 */
function manifestIdFor(appId: string): string {
  return appId.startsWith('app:') ? appId.slice(4) : appId
}

onMounted(() => {
  // 应用中心未编入本次构建时后端不提供 /api/v1/apps（404），跳过加载，避免无意义的请求。
  if (!isInternalAppEnabled('apps')) return
  // 加载已安装应用；失败时桌面仍可展示内置应用。
  void appsStore.load().catch(() => {})
})
</script>

<template>
  <main class="desktop-shell" data-testid="desktop-shell">
    <section class="desktop-icons" aria-label="桌面应用">
      <button
        v-for="app in apps"
        :key="app.id"
        type="button"
        class="desktop-icon"
        :data-testid="`app-icon-${app.id}`"
        @click="openApp(app)"
      >
        <AppIcon class="desktop-icon-glyph" :icon="app.icon" :icon-url="app.iconUrl" />
        <span class="desktop-icon-title">{{ app.title }}</span>
      </button>
    </section>

    <section class="window-layer" aria-label="窗口区">
      <WindowFrame v-for="win in wm.windows" :key="win.id" v-show="!win.minimized" :win="win">
        <component
          :is="componentFor(win.appId)"
          v-if="win.kind === 'native' && componentFor(win.appId)"
        />
        <AppSurface
          v-else-if="win.kind === 'iframe'"
          :app-id="manifestIdFor(win.appId)"
          :url="win.url ?? `/apps/${manifestIdFor(win.appId)}/`"
        />
      </WindowFrame>
    </section>

    <StartMenu v-if="startOpen" :apps="apps" @open="openApp" />
    <NotificationCenter />
    <Taskbar :start-open="startOpen" @toggle-start="toggleStart" />
  </main>
</template>

<style scoped>
.desktop-shell {
  position: relative;
  display: flex;
  flex-direction: column;
  width: 100%;
  height: 100vh;
  overflow: hidden;
  background: linear-gradient(135deg, #1e3a8a 0%, #0f766e 55%, #134e4a 100%);
  font-family: system-ui, -apple-system, 'Segoe UI', sans-serif;
}
.desktop-icons {
  display: grid;
  grid-auto-flow: column;
  grid-template-rows: repeat(4, auto);
  align-content: start;
  justify-content: start;
  gap: 12px;
  padding: 20px;
  flex: 1;
  min-height: 0;
}
.desktop-icon {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 6px;
  width: 88px;
  padding: 10px 6px;
  border: 1px solid transparent;
  border-radius: 8px;
  background: transparent;
  color: #fff;
  cursor: pointer;
  font-size: 12px;
  text-shadow: 0 1px 2px rgba(0, 0, 0, 0.35);
}
.desktop-icon:hover {
  background: rgba(255, 255, 255, 0.14);
  border-color: rgba(255, 255, 255, 0.28);
}
.desktop-icon-glyph {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 44px;
  height: 44px;
  border-radius: 10px;
  background: rgba(255, 255, 255, 0.18);
  font-size: 22px;
}
.desktop-icon-title {
  max-width: 100%;
  overflow: hidden;
  text-align: center;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.window-layer {
  position: absolute;
  inset: 0 0 44px 0;
  overflow: hidden;
  pointer-events: none;
}
.window-layer > * {
  pointer-events: auto;
}
</style>
