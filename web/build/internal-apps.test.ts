// @vitest-environment node
import { describe, expect, it, vi } from 'vitest'
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import type { Plugin } from 'vite'
import cases from '../../internal/internalapps/testdata/selection_cases.json'
import manifest from '../../internal/internalapps/apps.json'
import {
  VIRTUAL_MODULE_ID,
  ffosInternalAppsPlugin,
  loadManifest,
  parseSelection,
  renderVirtualModule,
} from './internal-apps'

/** 仓库根目录（本文件位于 web/build/）。 */
const REPO_ROOT = fileURLToPath(new URL('../..', import.meta.url))
/** 仓库清单中的应用顺序，即桌面顺序；取自清单本身，新增应用时不需要改这里。 */
const MANIFEST_ORDER = manifest.map((entry) => entry.id)
/** 错误信息里合法 ID 的列表（逗号加空格分隔），与清单顺序一致。 */
const VALID_LIST = MANIFEST_ORDER.join(', ')
/** 虚拟模块的启用 ID 导出行，用于断言渲染结果。 */
const idsExport = (ids: string[]) => `export const ENABLED_INTERNAL_APP_IDS = ${JSON.stringify(ids)}`

describe('loadManifest', () => {
  it('读取仓库清单：应用顺序固定，视图位于 web/src/views/', () => {
    const apps = loadManifest(REPO_ROOT)
    expect(apps.map((app) => app.id)).toEqual(MANIFEST_ORDER)
    for (const app of apps) expect(app.view.startsWith('web/src/views/')).toBe(true)
  })

  it('拒绝坏清单：未知字段、重复 ID、非法 ID、视图不在 web/ 下、视图文件不存在', () => {
    const root = mkdtempSync(path.join(os.tmpdir(), 'ffos-manifest-'))
    try {
      const manifestDir = path.join(root, 'internal', 'internalapps')
      const viewsDir = path.join(root, 'web', 'src', 'views')
      mkdirSync(manifestDir, { recursive: true })
      mkdirSync(viewsDir, { recursive: true })
      writeFileSync(path.join(viewsDir, 'A.vue'), '<template />')
      const entry = {
        id: 'alpha',
        title: 'A',
        icon: 'a',
        view: 'web/src/views/A.vue',
        width: 800,
        height: 600,
        adminOnly: false,
      }
      const bad: Array<[string, unknown[], RegExp]> = [
        ['未知字段', [{ ...entry, description: 'x' }], /unknown field "description"/],
        ['重复 ID', [entry, { ...entry }], /duplicate id "alpha"/],
        ['非法 ID', [{ ...entry, id: 'Alpha' }], /invalid id "Alpha"/],
        ['视图不在 web/ 下', [{ ...entry, view: 'src/views/A.vue' }], /must start with "web\/"/],
        ['视图文件不存在', [{ ...entry, view: 'web/src/views/Missing.vue' }], /Missing\.vue/],
      ]
      for (const [name, manifest, want] of bad) {
        writeFileSync(path.join(manifestDir, 'apps.json'), JSON.stringify(manifest))
        expect(() => loadManifest(root), name).toThrow(want)
      }
    } finally {
      rmSync(root, { recursive: true, force: true })
    }
  })
})

describe('parseSelection', () => {
  const apps = loadManifest(REPO_ROOT)

  // 与 Go 端 internalapps.TestParseSelectionCases 读取同一份用例表，保证两端对相同输入的判定一致。
  it.each(cases)('选择串 "$spec"', (tc) => {
    if (tc.ok) {
      expect(parseSelection(tc.spec, apps)).toEqual(tc.ids?.[0] === '*' ? MANIFEST_ORDER : tc.ids)
    } else {
      expect(() => parseSelection(tc.spec, apps)).toThrow(/internal apps selection: /)
    }
  })

  it('未设置 FFOS_APPS（undefined）时启用全部', () => {
    expect(parseSelection(undefined, apps)).toEqual(MANIFEST_ORDER)
  })

  // 未知 ID 与重复 ID 都要列出全部合法 ID，方便使用者对照改正。
  it.each([
    ['bogus', new RegExp(`unknown app "bogus".*${VALID_LIST}`)],
    ['files,files', new RegExp(`duplicate app "files".*${VALID_LIST}`)],
  ])('选择串 "$spec" 的错误信息点名问题并列出全部合法 ID', (spec, want) => {
    expect(() => parseSelection(spec, apps)).toThrow(want)
  })
})

describe('renderVirtualModule', () => {
  const apps = loadManifest(REPO_ROOT)
  const view = (name: string) => path.join(REPO_ROOT, 'web', 'src', 'views', name)

  it('只为启用的应用生成视图 import，并导出启用 ID', () => {
    const code = renderVirtualModule(apps, ['files', 'settings'], REPO_ROOT)
    expect(code).toContain(`'${view('FilesView.vue')}'`)
    expect(code).toContain(`'${view('SettingsView.vue')}'`)
    expect(code).not.toMatch(/DeviceView|AppsView|ResourceMonitorView/)
    expect(code).toContain(idsExport(['files', 'settings']))
  })

  it('应用元数据取自清单', () => {
    const code = renderVirtualModule(apps, ['files'], REPO_ROOT)
    expect(code).toContain('"title": "文件管理"')
    expect(code).toContain('"defaultWidth": 960')
    expect(code).toContain('"defaultHeight": 620')
    expect(code).toContain('"kind": "native"')
  })

  it('adminOnly 为 true 的应用带上该字段，为 false 的不带', () => {
    const restricted = { ...apps[0], id: 'secret', adminOnly: true }
    expect(renderVirtualModule([restricted], ['secret'], REPO_ROOT)).toContain('"adminOnly": true')
    expect(renderVirtualModule(apps, ['files'], REPO_ROOT)).not.toContain('"adminOnly"')
  })
})

/** Vite 的插件钩子：既可能直接是函数，也可能是 { handler, order } 对象。 */
type AnyHook = (...args: unknown[]) => unknown

/** 取出钩子的函数形式，测试据此直接调用钩子。 */
const hookOf = (hook: unknown): AnyHook => {
  if (!hook) throw new Error('插件没有这个钩子')
  return (typeof hook === 'function' ? hook : (hook as { handler: unknown }).handler) as AnyHook
}

describe('ffosInternalAppsPlugin', () => {
  const RESOLVED_ID = `\0${VIRTUAL_MODULE_ID}`

  /** 按给定环境变量执行 configResolved，返回已就绪的插件对象。 */
  function resolveWith(env: Record<string, string | undefined>): Plugin {
    const plugin = ffosInternalAppsPlugin({ repoRoot: REPO_ROOT, env })
    hookOf(plugin.configResolved)({} as never)
    return plugin
  }

  /** 调用插件的 load 钩子取虚拟模块源码。 */
  const loadCode = (plugin: Plugin) => hookOf(plugin.load)(RESOLVED_ID) as string

  it('解析并加载虚拟模块', () => {
    const plugin = resolveWith({})
    expect(hookOf(plugin.resolveId)(VIRTUAL_MODULE_ID, undefined, {} as never)).toBe(RESOLVED_ID)
    expect(loadCode(plugin)).toContain(idsExport(MANIFEST_ORDER))
  })

  it('FFOS_APPS 为空串时启用全部', () => {
    expect(loadCode(resolveWith({ FFOS_APPS: '' }))).toContain(idsExport(MANIFEST_ORDER))
  })

  it('FFOS_APPS 非法时在 configResolved 抛错并列出全部合法 ID', () => {
    expect(() => resolveWith({ FFOS_APPS: 'bogus' })).toThrow(
      new RegExp(`unknown app "bogus".*${VALID_LIST}`),
    )
  })

  it('vitest 下忽略 FFOS_APPS，始终启用全部', () => {
    const plugin = resolveWith({ VITEST: 'true', FFOS_APPS: 'bogus' })
    expect(loadCode(plugin)).toContain(idsExport(MANIFEST_ORDER))
  })

  it('构建时在产物根写入选择标记文件', () => {
    const plugin = resolveWith({ FFOS_APPS: 'files,settings' })
    const emitFile = vi.fn()
    hookOf(plugin.generateBundle).call({ emitFile } as never, {} as never, {} as never)
    expect(emitFile).toHaveBeenCalledWith({
      type: 'asset',
      fileName: 'ffos-internal-apps.json',
      source: '{"apps":["files","settings"]}',
    })
  })
})
