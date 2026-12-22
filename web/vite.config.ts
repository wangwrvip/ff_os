import { defineConfig } from 'vitest/config'
import vue from '@vitejs/plugin-vue'

// Vite 构建与 Vitest 测试配置（Node 18 兼容：固定 Vite 5）。
export default defineConfig({
  plugins: [vue()],
  base: '/',
  build: { outDir: 'dist', emptyOutDir: true },
  test: { environment: 'jsdom', globals: true, setupFiles: ['./src/test/setup.ts'] },
})
