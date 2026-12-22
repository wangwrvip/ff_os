<script setup lang="ts">
/**
 * 开始菜单：列出当前角色可见的应用（内置 + 已安装），点击打开窗口。
 */
import type { AppDef } from '../apps/registry'
import AppIcon from '../components/AppIcon.vue'

defineProps<{
  /** 当前角色可见的应用列表（由 DesktopShell 通过 getApps 计算）。 */
  apps: AppDef[]
}>()

const emit = defineEmits<{
  (e: 'open', app: AppDef): void
}>()
</script>

<template>
  <nav class="start-menu" data-testid="start-menu" aria-label="开始菜单">
    <h3 class="start-menu-title">应用</h3>
    <div class="start-menu-grid">
      <button
        v-for="app in apps"
        :key="app.id"
        type="button"
        class="start-app"
        :data-testid="`start-app-${app.id}`"
        @click="emit('open', app)"
      >
        <AppIcon class="start-app-icon" :icon="app.icon" :icon-url="app.iconUrl" />
        <span class="start-app-title">{{ app.title }}</span>
      </button>
    </div>
  </nav>
</template>

<style scoped>
.start-menu {
  position: absolute;
  left: 12px;
  bottom: 52px;
  z-index: 9000;
  width: 300px;
  padding: 12px;
  border: 1px solid #cbd5e1;
  border-radius: 10px;
  background: rgba(255, 255, 255, 0.97);
  box-shadow: 0 16px 40px rgba(15, 23, 42, 0.25);
  color: #0f172a;
  font-family: system-ui, -apple-system, 'Segoe UI', sans-serif;
}
.start-menu-title {
  margin: 0 0 10px;
  font-size: 13px;
  color: #64748b;
}
.start-menu-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
}
.start-app {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 10px;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  background: #fff;
  color: inherit;
  cursor: pointer;
  font-size: 13px;
  text-align: left;
}
.start-app:hover {
  background: #eff6ff;
  border-color: #93c5fd;
}
.start-app-icon {
  font-size: 16px;
}
</style>
