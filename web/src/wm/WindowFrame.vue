<script setup lang="ts">
/**
 * 单个窗口外壳：标题栏（拖拽移动 + 最小化/最大化/关闭按钮）、内容插槽与右下角缩放手柄。
 * 最小化由父级 DesktopShell 的 v-show 控制，本组件保持挂载以便切换时不丢内容状态。
 */
import { computed, onBeforeUnmount, ref } from 'vue'
import { useWindowStore, type WindowState } from './windowStore'
import AppIcon from '../components/AppIcon.vue'

const props = defineProps<{
  /** 当前窗口状态（来自 windowStore.windows 的响应式条目）。 */
  win: WindowState
}>()

const wm = useWindowStore()

/** 一次指针交互（移动窗口或缩放窗口）的起始快照。 */
interface Interaction {
  kind: 'move' | 'resize'
  pointerId: number
  startX: number
  startY: number
  originX: number
  originY: number
  originWidth: number
  originHeight: number
}

/** 当前正在进行的拖拽/缩放交互；null 表示空闲。 */
let interaction: Interaction | null = null
/** 是否正在拖拽（用于视觉样式与防止文本选中）。 */
const dragging = ref(false)
/** 发起 pointerdown 的元素，用于释放指针捕获。 */
let captureTarget: HTMLElement | null = null

/**
 * 窗口外框样式：最大化时铺满窗口层，否则使用记录的 x/y/width/height。
 * z-index 始终取自窗口状态，保证层叠顺序由 store 统一决定。
 */
const frameStyle = computed<Record<string, string | number>>(() => {
  if (props.win.maximized) {
    return { left: '0px', top: '0px', width: '100%', height: '100%', zIndex: props.win.zIndex }
  }
  return {
    left: `${props.win.x}px`,
    top: `${props.win.y}px`,
    width: `${props.win.width}px`,
    height: `${props.win.height}px`,
    zIndex: props.win.zIndex,
  }
})

/** 指针移动：按起始快照计算偏移并调用 store 更新坐标或尺寸（尺寸下限由 store 保证）。 */
function onPointerMove(ev: PointerEvent): void {
  if (!interaction) return
  const dx = ev.clientX - interaction.startX
  const dy = ev.clientY - interaction.startY
  if (interaction.kind === 'move') {
    wm.move(props.win.id, interaction.originX + dx, interaction.originY + dy)
  } else {
    wm.resize(props.win.id, interaction.originWidth + dx, interaction.originHeight + dy)
  }
}

/** 结束交互：解绑 window 上的临时监听并释放指针捕获，避免监听泄漏。 */
function endInteraction(): void {
  if (!interaction) return
  window.removeEventListener('pointermove', onPointerMove)
  window.removeEventListener('pointerup', endInteraction)
  window.removeEventListener('pointercancel', endInteraction)
  if (captureTarget && typeof captureTarget.releasePointerCapture === 'function') {
    try {
      captureTarget.releasePointerCapture(interaction.pointerId)
    } catch {
      // 指针已失效时忽略释放异常。
    }
  }
  interaction = null
  captureTarget = null
  dragging.value = false
}

/**
 * 开始拖拽/缩放：记录起点快照，绑定 window 级 pointermove/pointerup/pointercancel。
 * 统一由 endInteraction 解绑，组件卸载时也会调用它。
 */
function startInteraction(kind: Interaction['kind'], ev: PointerEvent): void {
  if (ev.button !== 0) return
  ev.preventDefault()
  const target = ev.currentTarget as HTMLElement | null
  interaction = {
    kind,
    pointerId: ev.pointerId,
    startX: ev.clientX,
    startY: ev.clientY,
    originX: props.win.x,
    originY: props.win.y,
    originWidth: props.win.width,
    originHeight: props.win.height,
  }
  captureTarget = target
  if (target && typeof target.setPointerCapture === 'function') {
    try {
      target.setPointerCapture(ev.pointerId)
    } catch {
      // 部分测试环境/浏览器不支持指针捕获，降级为 window 监听即可。
    }
  }
  window.addEventListener('pointermove', onPointerMove)
  window.addEventListener('pointerup', endInteraction)
  window.addEventListener('pointercancel', endInteraction)
  dragging.value = true
}

/** 标题栏按下：最大化状态下不拖拽，忽略窗口控制按钮区域。 */
function beginMove(ev: PointerEvent): void {
  if (props.win.maximized) return
  const target = ev.target as HTMLElement | null
  if (target && target.closest('[data-window-control]')) return
  startInteraction('move', ev)
}

/** 右下角手柄按下：开始缩放。 */
function beginResize(ev: PointerEvent): void {
  ev.stopPropagation()
  startInteraction('resize', ev)
}

// 组件销毁前清理可能残留的全局监听。
onBeforeUnmount(endInteraction)
</script>

<template>
  <div
    class="wm-window"
    :class="{ 'is-active': wm.activeId === win.id, 'is-maximized': win.maximized, 'is-dragging': dragging }"
    :style="frameStyle"
    :data-testid="`window-${win.appId}`"
    @pointerdown="wm.focus(win.id)"
  >
    <header class="wm-titlebar" @pointerdown="beginMove">
      <AppIcon class="wm-icon" :icon="win.icon" :icon-url="win.iconUrl" />
      <span class="wm-title" data-testid="window-title">{{ win.title }}</span>
      <div class="wm-controls">
        <button
          type="button"
          class="wm-control"
          data-window-control
          :data-testid="`window-minimize-${win.appId}`"
          aria-label="最小化"
          title="最小化"
          @pointerdown.stop
          @click.stop="wm.minimize(win.id)"
        >
          —
        </button>
        <button
          type="button"
          class="wm-control"
          data-window-control
          :data-testid="`window-maximize-${win.appId}`"
          aria-label="最大化"
          title="最大化/还原"
          @pointerdown.stop
          @click.stop="wm.toggleMaximize(win.id)"
        >
          {{ win.maximized ? '❐' : '□' }}
        </button>
        <button
          type="button"
          class="wm-control wm-control-close"
          data-window-control
          :data-testid="`window-close-${win.appId}`"
          aria-label="关闭"
          title="关闭"
          @pointerdown.stop
          @click.stop="wm.close(win.id)"
        >
          ×
        </button>
      </div>
    </header>
    <div class="wm-body">
      <slot />
    </div>
    <div
      class="wm-resize-handle"
      :data-testid="`window-resize-${win.appId}`"
      aria-hidden="true"
      @pointerdown="beginResize"
    />
  </div>
</template>

<style scoped>
.wm-window {
  position: absolute;
  display: flex;
  flex-direction: column;
  min-width: 320px;
  min-height: 200px;
  overflow: hidden;
  border: 1px solid #cbd5e1;
  border-radius: 8px;
  background: #fff;
  box-shadow: 0 12px 36px rgba(15, 23, 42, 0.22);
  color: #0f172a;
  font-family: system-ui, -apple-system, 'Segoe UI', sans-serif;
}
.wm-window.is-active {
  border-color: #2563eb;
  box-shadow: 0 16px 44px rgba(15, 23, 42, 0.3);
}
.wm-titlebar {
  display: flex;
  align-items: center;
  gap: 8px;
  height: 36px;
  padding: 0 8px 0 12px;
  background: #f1f5f9;
  border-bottom: 1px solid #e2e8f0;
  cursor: move;
  user-select: none;
  flex: 0 0 auto;
}
.wm-icon {
  font-size: 14px;
}
.wm-title {
  flex: 1;
  overflow: hidden;
  font-size: 13px;
  font-weight: 600;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.wm-controls {
  display: flex;
  gap: 4px;
}
.wm-control {
  width: 28px;
  height: 24px;
  border: none;
  border-radius: 4px;
  background: transparent;
  color: #334155;
  cursor: pointer;
  font-size: 14px;
  line-height: 1;
}
.wm-control:hover {
  background: #e2e8f0;
}
.wm-control-close:hover {
  background: #fee2e2;
  color: #dc2626;
}
.wm-body {
  position: relative;
  flex: 1;
  min-height: 0;
  overflow: auto;
  background: #fff;
}
.wm-resize-handle {
  position: absolute;
  right: 0;
  bottom: 0;
  width: 14px;
  height: 14px;
  cursor: nwse-resize;
  background: linear-gradient(135deg, transparent 50%, #cbd5e1 50%);
}
.wm-window.is-maximized .wm-resize-handle {
  display: none;
}
</style>
