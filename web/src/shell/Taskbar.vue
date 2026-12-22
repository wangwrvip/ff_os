<script setup lang="ts">
/**
 * 任务栏：开始按钮、已打开窗口列表（点击聚焦/恢复）、当前用户与注销。
 */
import { useRouter } from 'vue-router'
import { useAuthStore } from '../stores/auth'
import { useWindowStore } from '../wm/windowStore'
import AppIcon from '../components/AppIcon.vue'

defineProps<{
  /** 开始菜单是否展开（用于按钮高亮状态）。 */
  startOpen: boolean
}>()

const emit = defineEmits<{
  (e: 'toggle-start'): void
}>()

const auth = useAuthStore()
const wm = useWindowStore()
const router = useRouter()

/** 注销当前会话并跳转登录页（无论接口是否失败都清理本地状态）。 */
async function onLogout(): Promise<void> {
  try {
    await auth.logout()
  } finally {
    await router.push('/login')
  }
}
</script>

<template>
  <footer class="taskbar" data-testid="taskbar">
    <button
      type="button"
      class="start-button"
      :class="{ active: startOpen }"
      data-testid="start-button"
      @click="emit('toggle-start')"
    >
      开始
    </button>
    <div class="task-list">
      <button
        v-for="win in wm.windows"
        :key="win.id"
        type="button"
        class="task-item"
        :class="{ active: wm.activeId === win.id && !win.minimized, minimized: win.minimized }"
        :data-testid="`taskbar-item-${win.appId}`"
        @click="wm.focus(win.id)"
      >
        <AppIcon class="task-icon" :icon="win.icon" :icon-url="win.iconUrl" />
        <span class="task-title">{{ win.title }}</span>
      </button>
    </div>
    <div class="taskbar-spacer" />
    <span class="taskbar-user" data-testid="current-user">{{ auth.user?.username ?? '未登录' }}</span>
    <button type="button" class="logout-button" data-testid="logout" @click="onLogout">注销</button>
  </footer>
</template>

<style scoped>
.taskbar {
  display: flex;
  align-items: center;
  gap: 8px;
  height: 44px;
  padding: 0 12px;
  background: rgba(15, 23, 42, 0.88);
  color: #f8fafc;
  font-family: system-ui, -apple-system, 'Segoe UI', sans-serif;
  flex: 0 0 auto;
}
.start-button,
.task-item,
.logout-button {
  height: 30px;
  padding: 0 12px;
  border: 1px solid transparent;
  border-radius: 6px;
  background: rgba(255, 255, 255, 0.1);
  color: inherit;
  cursor: pointer;
  font-size: 13px;
}
.start-button.active,
.task-item.active {
  border-color: #60a5fa;
  background: rgba(96, 165, 250, 0.3);
}
.task-item.minimized {
  opacity: 0.6;
}
.task-item {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  max-width: 180px;
}
.task-title {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.task-list {
  display: flex;
  gap: 6px;
  overflow: hidden;
}
.taskbar-spacer {
  flex: 1;
}
.taskbar-user {
  font-size: 13px;
  opacity: 0.9;
}
.logout-button:hover,
.start-button:hover,
.task-item:hover {
  background: rgba(255, 255, 255, 0.2);
}
</style>
