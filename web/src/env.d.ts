/// <reference types="vite/client" />

declare module '*.vue' {
  import type { DefineComponent } from 'vue'
  const component: DefineComponent<Record<string, unknown>, Record<string, unknown>, unknown>
  export default component
}

/**
 * 内部应用裁剪插件（web/build/internal-apps.ts）在构建期生成的虚拟模块。
 * 这里只声明类型；实际内容随环境变量 FFOS_APPS 变化，测试可在 vitest 中 mock 它。
 */
declare module 'virtual:ffos-internal-apps' {
  import type { AppDef } from './apps/registry'

  /** 本次构建启用的内置应用（只含启用项，顺序与 internal/internalapps/apps.json 一致）。 */
  export const BUILTIN_APPS: AppDef[]

  /** 本次构建启用的内部应用 ID。 */
  export const ENABLED_INTERNAL_APP_IDS: string[]
}
