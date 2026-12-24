/**
 * 资源监视器轮询：按固定间隔调用 fetcher，把每一拍数据交给 onData。
 * 规则（设计文档第 4 节「轮询」）：
 * - start() 立即请求一次，之后每 intervalMs 请求一次；
 * - 同一时刻只有一个进行中的请求，上一次未返回时跳过本次；
 * - 页面不可见（document.visibilityState === 'hidden'）时暂停，恢复可见时立即请求一次并重新计时；
 * - enabled() 每次请求前求值，返回 false 时跳过本次；
 * - 请求失败时只把可读文案写入 error，保留调用方已有的数据，不打断后续轮询；成功后清空 error；
 * - stop() 与作用域销毁时清除定时器、移除可见性监听并中止进行中的请求。
 */
import { getCurrentScope, onScopeDispose, ref, type Ref } from 'vue'

/** 轮询参数。 */
export interface ResmonPollingOptions<T> {
  /** 请求函数：接收 AbortSignal（stop 时会被中止），返回一拍数据。 */
  fetcher: (signal?: AbortSignal) => Promise<T>
  /** 每次成功请求后调用，传入本次数据；调用方在此保存数据。 */
  onData: (data: T) => void
  /** 轮询间隔（毫秒），默认 3000。 */
  intervalMs?: number
  /** 每次请求前求值；返回 false 时跳过本次请求。默认恒为 true。 */
  enabled?: () => boolean
}

/** 轮询句柄。 */
export interface ResmonPollingHandle {
  /** 启动：立即请求一次并按间隔轮询；重复调用无效果。在作用域内调用时自动注册销毁清理。 */
  start: () => void
  /** 停止：清除定时器、移除可见性监听并中止进行中的请求；重复调用无效果。 */
  stop: () => void
  /** 最近一次请求失败的错误文案；成功后清空，空串表示无错误。 */
  error: Ref<string>
}

/** 默认轮询间隔（毫秒），与设计文档的 3 秒一致。 */
const DEFAULT_INTERVAL_MS = 3000

/**
 * 创建一个轮询实例。
 * 参数：options — 轮询参数（fetcher 与 onData 必填，intervalMs 与 enabled 可选）。
 * 返回：start / stop 与 error 组成的句柄。
 * 注意：每个实例各自持有定时器与监听器，多个实例互不影响；onData 在请求成功后被同步调用，
 *       其异常不会被当作请求失败。
 */
export function useResmonPolling<T>(options: ResmonPollingOptions<T>): ResmonPollingHandle {
  const intervalMs = options.intervalMs ?? DEFAULT_INTERVAL_MS
  const enabled = options.enabled ?? (() => true)
  /** 最近一次失败的错误文案（空串表示无错误）。 */
  const error = ref('')

  /** 是否处于「应运行」状态：start 后为 true，stop 后为 false。 */
  let running = false
  /** 间隔定时器句柄；为 null 表示当前未持有定时器（未运行或页面不可见）。 */
  let timer: ReturnType<typeof setInterval> | null = null
  /** 进行中请求的 AbortController；为 null 表示没有进行中的请求。 */
  let inFlight: AbortController | null = null
  /** 是否已向当前作用域注册过清理函数（避免重复注册）。 */
  let disposeRegistered = false

  /** 当前页面是否不可见。 */
  function isHidden(): boolean {
    return document.visibilityState === 'hidden'
  }

  /** 请求一次：并发中、页面不可见或 enabled() 为 false 时直接跳过。 */
  async function tick(): Promise<void> {
    if (inFlight || isHidden() || !enabled()) return
    const ctrl = new AbortController()
    inFlight = ctrl
    let data: T
    try {
      data = await options.fetcher(ctrl.signal)
    } catch (err) {
      // stop() 或作用域销毁中止了请求，属于主动行为，不作为错误展示。
      if (!ctrl.signal.aborted) error.value = err instanceof Error ? err.message : String(err)
      return
    } finally {
      // 只清理自己的占位：stop() 后若已开始新的请求，不能误清掉新请求的状态。
      if (inFlight === ctrl) inFlight = null
    }
    error.value = ''
    options.onData(data)
  }

  /** 按运行状态与可见性决定是否持有定时器（页面不可见时真正释放定时器）。 */
  function syncTimer(): void {
    const shouldRun = running && !isHidden()
    if (shouldRun && timer === null) {
      timer = setInterval(() => void tick(), intervalMs)
    } else if (!shouldRun && timer !== null) {
      clearInterval(timer)
      timer = null
    }
  }

  /** 页面可见性变化：恢复可见时立即采样一次，并同步定时器。 */
  function onVisibilityChange(): void {
    if (!running) return
    if (!isHidden()) void tick()
    syncTimer()
  }

  /** 启动轮询。 */
  function start(): void {
    if (running) return
    running = true
    if (!isHidden()) void tick()
    syncTimer()
    document.addEventListener('visibilitychange', onVisibilityChange)
    // 在组件 setup（或其它作用域）内调用时，作用域销毁即停止轮询。
    if (!disposeRegistered && getCurrentScope()) {
      onScopeDispose(stop)
      disposeRegistered = true
    }
  }

  /** 停止轮询并释放全部资源。 */
  function stop(): void {
    if (!running) return
    running = false
    syncTimer()
    document.removeEventListener('visibilitychange', onVisibilityChange)
    // 先释放占位再中止：之后立刻 start() 时能立即发出新请求，旧请求的收尾不会影响它。
    const ctrl = inFlight
    inFlight = null
    ctrl?.abort()
  }

  return { start, stop, error }
}
