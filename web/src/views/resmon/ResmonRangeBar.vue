<script setup lang="ts">
/**
 * 曲线范围栏：在「实时 / 1 小时 / 6 小时 / 24 小时 / 7 天」之间切换。
 * 只负责展示与发出选择事件，范围状态的持有者由各面板自己决定。
 */
import { RESMON_RANGES, type ResmonRangeKey } from './resmonRange'

const props = defineProps<{
  /** 当前选中的范围键。 */
  modelValue: ResmonRangeKey
}>()

const emit = defineEmits<{
  /** 用户点击了某个范围按钮。 */
  (e: 'update:modelValue', key: ResmonRangeKey): void
}>()
</script>

<template>
  <div class="range-bar" role="group" aria-label="曲线时间范围">
    <button
      v-for="r in RESMON_RANGES"
      :key="r.key"
      type="button"
      class="range-button"
      :class="{ active: modelValue === r.key }"
      :data-testid="`range-${r.key}`"
      @click="emit('update:modelValue', r.key)"
    >{{ r.label }}</button>
  </div>
</template>

<style scoped>
.range-bar {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.range-button {
  padding: 5px 12px;
  border: 1px solid #cbd5e1;
  border-radius: 6px;
  background: #fff;
  color: #475569;
  cursor: pointer;
  font-size: 12px;
}
.range-button.active {
  background: #eff6ff;
  border-color: #93c5fd;
  color: #1d4ed8;
  font-weight: 600;
}
</style>
