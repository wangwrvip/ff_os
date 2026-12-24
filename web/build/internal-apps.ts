/**
 * ffos 内部应用裁剪插件。
 *
 * 读取仓库清单 internal/internalapps/apps.json（与 Go 侧 internal/internalapps 内嵌的是同一个文件），
 * 按环境变量 FFOS_APPS 决定本次构建携带哪些内置应用，并做两件事：
 *   1. 提供虚拟模块 virtual:ffos-internal-apps：只为启用的应用生成视图 import，
 *      导出 BUILTIN_APPS 与 ENABLED_INTERNAL_APP_IDS 供 web/src/apps/registry.ts 消费；
 *   2. 在产物根写入选择标记 ffos-internal-apps.json，供 ffos serve 启动时自检前后端选择是否一致。
 *
 * 选择串的解析规则与 Go 侧 internalapps.ParseSelection 完全一致，两端共用同一份用例表
 * internal/internalapps/testdata/selection_cases.json。
 */
import type { Plugin, ResolvedConfig } from 'vite'
import { existsSync, readFileSync } from 'node:fs'
import path from 'node:path'

/** InternalApp 是清单中的一个内置（内部）应用条目，字段与 internal/internalapps/apps.json 一一对应。 */
export interface InternalApp {
  /** 应用唯一标识：小写字母开头，其后为小写字母、数字或连字符；清单内唯一，也是选择串中使用的名称。 */
  id: string
  /** 桌面图标与窗口标题。 */
  title: string
  /** 图标字符（emoji）。 */
  icon: string
  /** 前端视图文件路径，相对仓库根，必须位于 web/ 下且文件存在。 */
  view: string
  /** 新窗口默认宽度（像素），必须大于 0。 */
  width: number
  /** 新窗口默认高度（像素），必须大于 0。 */
  height: number
  /** 为 true 时仅管理员可见。 */
  adminOnly: boolean
}

/** 环境变量来源；默认取 process.env，测试可以注入。 */
export type EnvSource = Record<string, string | undefined>

/** 插件选项。 */
export interface InternalAppsPluginOptions {
  /** 仓库根目录的绝对路径，清单与视图都相对它解析。 */
  repoRoot: string
  /** 环境变量来源，省略时使用 process.env。 */
  env?: EnvSource
}

/** 清单相对仓库根的路径；Go 侧通过 //go:embed 读取同一个文件。 */
const MANIFEST_REL = path.join('internal', 'internalapps', 'apps.json')
/** 清单条目允许出现的全部字段；多出字段说明清单与解析代码不一致。 */
const MANIFEST_FIELDS = ['id', 'title', 'icon', 'view', 'width', 'height', 'adminOnly']
/** 必须为非空字符串的字段。 */
const REQUIRED_TEXT_FIELDS = ['id', 'title', 'icon', 'view'] as const
/** 合法应用 ID 的格式，与 Go 侧 internalapps 的 idPattern 一致。 */
const ID_PATTERN = /^[a-z][a-z0-9-]*$/

/** 虚拟模块 ID：前端注册表从这里读取本次构建启用的内置应用。 */
export const VIRTUAL_MODULE_ID = 'virtual:ffos-internal-apps'
/** 解析后的虚拟模块 ID。加 \0 前缀是 Vite 虚拟模块的约定，避免被其它插件当成真实文件路径处理。 */
const RESOLVED_MODULE_ID = `\0${VIRTUAL_MODULE_ID}`
/** 选择标记文件名，位于构建产物根目录。 */
export const SELECTION_FILE = 'ffos-internal-apps.json'

/**
 * loadManifest 读取并校验内部应用清单。
 * 用途：构建启动时加载 apps.json；字段拼错或取值非法时立即报错，而不是带着零值继续构建。
 * 参数：repoRoot — 仓库根目录的绝对路径，不能为空。
 * 返回：清单条目，顺序与 apps.json 一致（即桌面顺序）。
 * 错误：清单无法读取或不是合法 JSON、不是非空数组、条目不是对象、存在未知字段、字段类型或取值不合法、
 *       id 不合法或重复、view 不以 web/ 开头或文件不存在时，抛出 Error（信息以 "internal apps manifest: " 开头）。
 * 注意：只读文件，不产生副作用。
 */
export function loadManifest(repoRoot: string): InternalApp[] {
  const file = path.join(repoRoot, MANIFEST_REL)
  let parsed: unknown
  try {
    parsed = JSON.parse(readFileSync(file, 'utf8'))
  } catch (err) {
    throw new Error(`internal apps manifest: cannot read or parse ${file}: ${(err as Error).message}`)
  }
  if (!Array.isArray(parsed) || parsed.length === 0) {
    throw new Error(`internal apps manifest: ${file} must be a non-empty array`)
  }
  const seen = new Set<string>()
  return parsed.map((raw, index) => {
    if (typeof raw !== 'object' || raw === null || Array.isArray(raw)) {
      throw new Error(`internal apps manifest: apps.json[${index}] must be an object`)
    }
    const entry = raw as Record<string, unknown>
    // 拒绝未知字段：字段名拼错时不能被静默当成零值。
    const unknown = Object.keys(entry).filter((key) => !MANIFEST_FIELDS.includes(key))
    if (unknown.length > 0) {
      throw new Error(`internal apps manifest: unknown field "${unknown[0]}" in apps.json[${index}]`)
    }
    for (const key of REQUIRED_TEXT_FIELDS) {
      if (typeof entry[key] !== 'string' || entry[key] === '') {
        throw new Error(`internal apps manifest: apps.json[${index}]: "${key}" must be a non-empty string`)
      }
    }
    if (
      typeof entry.width !== 'number' ||
      typeof entry.height !== 'number' ||
      !(entry.width > 0) ||
      !(entry.height > 0)
    ) {
      throw new Error(
        `internal apps manifest: apps.json[${index}]: "width" and "height" must be positive numbers`,
      )
    }
    if (typeof entry.adminOnly !== 'boolean') {
      throw new Error(`internal apps manifest: apps.json[${index}]: "adminOnly" must be a boolean`)
    }
    const app: InternalApp = {
      id: entry.id as string,
      title: entry.title as string,
      icon: entry.icon as string,
      view: entry.view as string,
      width: entry.width,
      height: entry.height,
      adminOnly: entry.adminOnly,
    }
    if (!ID_PATTERN.test(app.id)) {
      throw new Error(`internal apps manifest: apps.json[${index}]: invalid id "${app.id}"`)
    }
    if (seen.has(app.id)) {
      throw new Error(`internal apps manifest: apps.json[${index}]: duplicate id "${app.id}"`)
    }
    seen.add(app.id)
    // 视图必须在 web/ 之内：只有 web/ 下的文件才受前端构建与类型检查约束。
    if (!app.view.startsWith('web/')) {
      throw new Error(
        `internal apps manifest: apps.json[${index}] (${app.id}): view "${app.view}" must start with "web/"`,
      )
    }
    if (!existsSync(path.join(repoRoot, app.view))) {
      throw new Error(
        `internal apps manifest: apps.json[${index}] (${app.id}): view file not found: ${app.view}`,
      )
    }
    return app
  })
}

/**
 * parseSelection 解析应用选择串。
 * 用途：把环境变量 FFOS_APPS 的值转换为启用的应用 ID；规则与 Go 侧 internalapps.ParseSelection 一致。
 * 参数：spec — 选择串，undefined 表示未设置；manifest — loadManifest 的结果，用来取得合法 ID 与清单顺序。
 * 返回：启用的应用 ID，按清单顺序排列（与选择串的书写顺序无关）。
 * 错误：含空项、未知 ID、重复 ID 时抛出 Error（信息以 "internal apps selection: " 开头）。
 * 注意：空串、纯空白与 "all" 都表示全部应用。
 */
export function parseSelection(spec: string | undefined, manifest: readonly InternalApp[]): string[] {
  const order = manifest.map((app) => app.id)
  const text = (spec ?? '').trim()
  if (text === '' || text === 'all') return order
  const chosen = new Set<string>()
  for (const raw of text.split(',')) {
    const id = raw.trim()
    if (id === '') {
      throw new Error(`internal apps selection: empty item in "${text}"`)
    }
    if (!order.includes(id)) {
      throw new Error(`internal apps selection: unknown app "${id}" (valid: ${order.join(', ')})`)
    }
    // 重复 ID 多半是复制粘贴出错，按非法处理而不是静默去重。
    if (chosen.has(id)) {
      throw new Error(`internal apps selection: duplicate app "${id}" (valid: ${order.join(', ')})`)
    }
    chosen.add(id)
  }
  return order.filter((id) => chosen.has(id))
}

/**
 * renderVirtualModule 生成虚拟模块 virtual:ffos-internal-apps 的源码。
 * 用途：只为启用的应用生成视图 import，使未启用应用的视图不进入模块图、不进入产物。
 * 参数：manifest — 清单；enabledIds — 启用的应用 ID（应来自 parseSelection）；repoRoot — 仓库根目录的绝对路径。
 * 返回：ES 模块源码，导出 BUILTIN_APPS（AppDef[]）与 ENABLED_INTERNAL_APP_IDS（string[]）。
 * 错误：无（清单与选择已由前面两个函数校验）。
 * 注意：视图使用绝对路径 import——虚拟模块没有真实的文件位置，相对路径无法解析。
 *       导出形状由 web/src/env.d.ts 中的模块声明约束，修改这里时必须同步。
 */
export function renderVirtualModule(
  manifest: readonly InternalApp[],
  enabledIds: readonly string[],
  repoRoot: string,
): string {
  const enabled = new Set(enabledIds)
  // component 的占位符：先放进 JSON 对象，再替换成 import 得到的变量名。
  const COMPONENT_PLACEHOLDER = '__FFOS_APP_COMPONENT__'
  const defs: Array<{ app: InternalApp; local: string }> = []
  let code = ''
  manifest.forEach((app, index) => {
    if (!enabled.has(app.id)) return
    const local = `__ffos_app_view_${index}`
    defs.push({ app, local })
    code += `import ${local} from '${path.join(repoRoot, app.view).split(path.sep).join('/')}'\n`
  })
  code += '\n'
  code +=
    '/** 本次构建启用的内置应用；元数据取自 internal/internalapps/apps.json，顺序与清单一致。' +
    '由构建插件 web/build/internal-apps.ts 生成，请勿手工修改。 */\n'
  code += 'export const BUILTIN_APPS = [\n'
  for (const { app, local } of defs) {
    const def: Record<string, unknown> = {
      id: app.id,
      title: app.title,
      icon: app.icon,
      kind: 'native',
      component: COMPONENT_PLACEHOLDER,
      defaultWidth: app.width,
      defaultHeight: app.height,
    }
    // adminOnly 为 false 时不输出该键，与引入清单之前的对象形状一致。
    if (app.adminOnly) def.adminOnly = true
    const literal = JSON.stringify(def, null, 2)
      .replace(JSON.stringify(COMPONENT_PLACEHOLDER), local)
      .split('\n')
      .map((line) => `  ${line}`)
      .join('\n')
    code += `${literal},\n`
  }
  code += ']\n\n'
  code += '/** 本次构建启用的内部应用 ID。 */\n'
  code += `export const ENABLED_INTERNAL_APP_IDS = ${JSON.stringify(enabledIds)}\n`
  return code
}

/**
 * ffosInternalAppsPlugin 创建内部应用裁剪插件（Vite 与 Vitest 共用同一份配置，因此两边都会执行它）。
 * 用途：在 configResolved 阶段校验选择（此时构建尚未清空输出目录，失败不会破坏 web/dist），
 *       提供虚拟模块，并在产物根写入选择标记。
 * 参数：options — 仓库根目录与环境变量来源。
 * 返回：Vite Plugin。
 * 错误：清单非法或 FFOS_APPS 非法时，在 configResolved 钩子中抛出 Error，构建失败。
 * 注意：Vitest 下（环境变量 VITEST 为 "true"）忽略 FFOS_APPS、始终按全量处理，
 *       保证单元测试的结果不受 shell 中残留的 FFOS_APPS 影响；裁剪行为由显式 mock 虚拟模块的
 *       测试与端到端脚本 tests/build_selection_test.sh 覆盖。
 */
export function ffosInternalAppsPlugin(options: InternalAppsPluginOptions): Plugin {
  const env: EnvSource = options.env ?? process.env
  let manifest: InternalApp[] = []
  let enabledIds: string[] = []
  return {
    name: 'ffos-internal-apps',
    configResolved(_config: ResolvedConfig) {
      manifest = loadManifest(options.repoRoot)
      const spec = env.VITEST === 'true' ? '' : env.FFOS_APPS
      enabledIds = parseSelection(spec, manifest)
    },
    resolveId(id) {
      // 只认虚拟模块 ID 本身；其它 id 交给后续插件。
      return id === VIRTUAL_MODULE_ID ? RESOLVED_MODULE_ID : null
    },
    load(id) {
      if (id !== RESOLVED_MODULE_ID) return null
      return renderVirtualModule(manifest, enabledIds, options.repoRoot)
    },
    generateBundle() {
      // 产物根目录的选择标记：{"apps":[…]}，顺序与清单一致。
      this.emitFile({
        type: 'asset',
        fileName: SELECTION_FILE,
        source: JSON.stringify({ apps: enabledIds }),
      })
    },
  }
}
