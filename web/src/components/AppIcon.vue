<script setup lang="ts">
/**
 * 应用图标渲染组件：
 * - 已安装应用传入 iconUrl（后端 /api/v1/apps/<id>/icon）时显示图片，避免显示 icon.svg 文本；
 * - 内置应用未传 iconUrl 时显示字符/emoji 图标。
 */
defineProps<{
  /** 原始图标字符或 manifest 图标路径（无 iconUrl 时显示）。 */
  icon: string
  /** 后端提供的图标图片地址（可选）。 */
  iconUrl?: string
}>()
</script>

<template>
  <span class="app-icon-render" aria-hidden="true">
    <img v-if="iconUrl" :src="iconUrl" alt="" draggable="false" />
    <template v-else>{{ icon }}</template>
  </span>
</template>

<style scoped>
.app-icon-render {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex: 0 0 auto;
  line-height: 1;
}
.app-icon-render img {
  display: block;
  width: 1.6em;
  height: 1.6em;
  object-fit: contain;
  pointer-events: none;
}
</style>
