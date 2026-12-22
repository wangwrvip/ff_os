<script setup lang="ts">
/**
 * 通知中心：右下角显示最近的桌面通知，可单条关闭。
 */
import { useNotificationsStore } from '../stores/notifications'

const notifications = useNotificationsStore()
</script>

<template>
  <aside class="notification-center" data-testid="notification-center" aria-live="polite">
    <div
      v-for="item in notifications.items"
      :key="item.id"
      class="notification-item"
      data-testid="notification-item"
    >
      <span class="notification-text">{{ item.text }}</span>
      <button
        type="button"
        class="notification-close"
        aria-label="关闭通知"
        @click="notifications.remove(item.id)"
      >
        ×
      </button>
    </div>
  </aside>
</template>

<style scoped>
.notification-center {
  position: absolute;
  right: 12px;
  bottom: 56px;
  z-index: 9500;
  display: flex;
  flex-direction: column;
  gap: 8px;
  width: 280px;
  pointer-events: none;
  font-family: system-ui, -apple-system, 'Segoe UI', sans-serif;
}
.notification-item {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  padding: 10px 12px;
  border: 1px solid #cbd5e1;
  border-radius: 8px;
  background: #fff;
  box-shadow: 0 8px 24px rgba(15, 23, 42, 0.2);
  color: #0f172a;
  font-size: 13px;
  pointer-events: auto;
}
.notification-text {
  flex: 1;
  line-height: 1.45;
  word-break: break-word;
}
.notification-close {
  border: none;
  background: transparent;
  color: #64748b;
  cursor: pointer;
  font-size: 15px;
  line-height: 1;
}
</style>
