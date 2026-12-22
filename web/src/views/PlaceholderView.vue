<script setup lang="ts">
/**
 * 占位视图：各核心模块前端实现前的统一展示组件。
 * 后续任务会用真实模块视图替换对应 *View.vue。
 */
defineProps<{
  /** 模块标题（例如「文件管理」）。 */
  title: string
}>()
</script>

<template>
  <section class="placeholder-view" data-testid="placeholder-view">
    <h2>{{ title }}</h2>
    <p>待实现</p>
  </section>
</template>

<style scoped>
.placeholder-view {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  height: 100%;
  color: #475569;
  font-family: system-ui, -apple-system, 'Segoe UI', sans-serif;
}
</style>
