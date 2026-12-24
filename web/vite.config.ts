import { fileURLToPath } from 'node:url'
import path from 'node:path'
import { defineConfig } from 'vitest/config'
import vue from '@vitejs/plugin-vue'
import { ffosInternalAppsPlugin } from './build/internal-apps'

// Vite 构建与 Vitest 测试配置（Node 18 兼容：固定 Vite 5）。

// 本文件位于 web/，仓库根是上一级；内部应用清单与视图路径都相对仓库根解析。
const repoRoot = fileURLToPath(new URL('..', import.meta.url))

export default defineConfig({
  // 内部应用裁剪：按环境变量 FFOS_APPS 只打包选中的内置应用视图（规则见 build/internal-apps.ts）。
  plugins: [vue(), ffosInternalAppsPlugin({ repoRoot })],
  base: '/',
  build: { outDir: 'dist', emptyOutDir: true },
  test: { environment: 'jsdom', globals: true, setupFiles: ['./src/test/setup.ts'] },
})
