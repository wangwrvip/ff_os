<script setup lang="ts">
/**
 * 通用确认对话框：所有删除、卸载等破坏性操作前使用。
 * 父组件通过 v-if 控制显示，监听 confirm/cancel 执行后续操作。
 */
withDefaults(
  defineProps<{
    /** 对话框标题（例如「删除文件」）。 */
    title: string
    /** 说明文字（待确认的操作后果）。 */
    message: string
    /** 确认按钮文案，缺省为「确认」。 */
    confirmText?: string
  }>(),
  { confirmText: '确认' },
)

const emit = defineEmits<{
  (e: 'confirm'): void
  (e: 'cancel'): void
}>()
</script>

<template>
  <div class="confirm-overlay" @click.self="emit('cancel')">
    <div class="confirm-dialog" role="dialog" aria-modal="true" data-testid="confirm-dialog">
      <h3 class="confirm-title">{{ title }}</h3>
      <p class="confirm-message">{{ message }}</p>
      <!-- 可选插槽：允许调用方在确认前补充输入项（例如挂载点）。 -->
      <slot />
      <div class="confirm-actions">
        <button type="button" class="btn" data-testid="confirm-cancel" @click="emit('cancel')">取消</button>
        <button type="button" class="btn btn-danger" data-testid="confirm-ok" @click="emit('confirm')">
          {{ confirmText }}
        </button>
      </div>
    </div>
  </div>
</template>

<style scoped>
.confirm-overlay {
  position: fixed;
  inset: 0;
  z-index: 10000;
  display: flex;
  align-items: center;
  justify-content: center;
  background: rgba(15, 23, 42, 0.35);
}
.confirm-dialog {
  width: min(400px, calc(100vw - 32px));
  padding: 20px;
  border-radius: 10px;
  background: #fff;
  box-shadow: 0 18px 48px rgba(15, 23, 42, 0.25);
  color: #0f172a;
  font-family: system-ui, -apple-system, 'Segoe UI', sans-serif;
}
.confirm-title {
  margin: 0 0 8px;
  font-size: 16px;
}
.confirm-message {
  margin: 0 0 18px;
  color: #475569;
  font-size: 14px;
  line-height: 1.5;
  white-space: pre-wrap;
}
.confirm-actions {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}
.btn {
  padding: 6px 14px;
  border: 1px solid #cbd5e1;
  border-radius: 6px;
  background: #fff;
  color: #0f172a;
  cursor: pointer;
  font-size: 13px;
}
.btn-danger {
  border-color: #dc2626;
  background: #dc2626;
  color: #fff;
}
</style>
