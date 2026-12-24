import { describe, it, expect, vi, beforeEach, afterEach, type Mock } from 'vitest'
import { effectScope } from 'vue'
import { useResmonPolling } from './useResmonPolling'

/**
 * 轮询 composable 的单元测试：用假定时器驱动，断言请求时机与错误文案，
 * 不依赖任何真实网络。
 */

/** 示例数据类型：只需能区分不同拍即可。 */
interface Sample {
  ok: boolean
}

/** fetcher 的参数元组（与 useResmonPolling 的 fetcher 签名一致）。 */
type FetcherArgs = [signal?: AbortSignal]

/** 带类型的 fetcher mock。 */
type FetcherMock = Mock<FetcherArgs, Promise<Sample>>

/** 构造一个按顺序返回给定结果的 fetcher。 */
function sequentialFetch(results: Array<Sample | Error | string>): FetcherMock {
  const fetcher = vi.fn<FetcherArgs, Promise<Sample>>()
  for (const result of results) {
    if (result instanceof Error || typeof result === 'string') fetcher.mockRejectedValueOnce(result)
    else fetcher.mockResolvedValueOnce(result)
  }
  return fetcher
}

/** 覆盖 document.visibilityState（jsdom 中为原型上的 getter）。 */
function setVisibility(state: DocumentVisibilityState): void {
  vi.spyOn(document, 'visibilityState', 'get').mockReturnValue(state)
}

/** 派发 visibilitychange 事件，模拟用户切换标签页。 */
function dispatchVisibilityChange(): void {
  document.dispatchEvent(new Event('visibilitychange'))
}

/** 让已排队的 Promise 链跑完（不推进定时器）。 */
async function flush(): Promise<void> {
  await vi.advanceTimersByTimeAsync(0)
}

describe('useResmonPolling', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    setVisibility('visible')
  })

  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  it('start 后立即请求一次，之后每 3000 毫秒请求一次；stop 后不再请求', async () => {
    const fetcher = sequentialFetch([{ ok: true }, { ok: true }, { ok: true }, { ok: true }])
    const onData = vi.fn()
    const polling = useResmonPolling<Sample>({ fetcher, onData })

    polling.start()
    expect(fetcher).toHaveBeenCalledTimes(1)

    await vi.advanceTimersByTimeAsync(3000)
    expect(fetcher).toHaveBeenCalledTimes(2)

    await vi.advanceTimersByTimeAsync(6000)
    expect(fetcher).toHaveBeenCalledTimes(4)
    expect(onData).toHaveBeenCalledTimes(4)

    polling.stop()
    await vi.advanceTimersByTimeAsync(9000)
    expect(fetcher).toHaveBeenCalledTimes(4)
  })

  it('重复调用 start() 不会叠加定时器', async () => {
    const fetcher = sequentialFetch([{ ok: true }, { ok: true }, { ok: true }])
    const polling = useResmonPolling<Sample>({ fetcher, onData: vi.fn() })

    polling.start()
    polling.start()
    await vi.advanceTimersByTimeAsync(3000)
    expect(fetcher).toHaveBeenCalledTimes(2)
  })

  it('请求失败时 error 为可读文案且不打断轮询，成功后 error 清空', async () => {
    const fetcher = sequentialFetch([new Error('网络异常'), 'boom', { ok: true }])
    const onData = vi.fn()
    const polling = useResmonPolling<Sample>({ fetcher, onData })

    polling.start()
    await flush()
    expect(polling.error.value).toBe('网络异常')
    expect(onData).not.toHaveBeenCalled()

    await vi.advanceTimersByTimeAsync(3000)
    expect(fetcher).toHaveBeenCalledTimes(2)
    expect(polling.error.value).toBe('boom')

    await vi.advanceTimersByTimeAsync(3000)
    expect(fetcher).toHaveBeenCalledTimes(3)
    expect(onData).toHaveBeenCalledWith({ ok: true })
    expect(polling.error.value).toBe('')
  })

  it('页面不可见时不请求；恢复可见并派发 visibilitychange 后立即请求一次', async () => {
    setVisibility('hidden')
    const fetcher = sequentialFetch([{ ok: true }, { ok: true }])
    const polling = useResmonPolling<Sample>({ fetcher, onData: vi.fn() })

    polling.start()
    await vi.advanceTimersByTimeAsync(6000)
    expect(fetcher).not.toHaveBeenCalled()

    setVisibility('visible')
    dispatchVisibilityChange()
    expect(fetcher).toHaveBeenCalledTimes(1)

    await vi.advanceTimersByTimeAsync(3000)
    expect(fetcher).toHaveBeenCalledTimes(2)
  })

  it('轮询中页面变为不可见后暂停，恢复可见时立即请求一次', async () => {
    const fetcher = sequentialFetch([{ ok: true }, { ok: true }])
    const polling = useResmonPolling<Sample>({ fetcher, onData: vi.fn() })

    polling.start()
    expect(fetcher).toHaveBeenCalledTimes(1)

    setVisibility('hidden')
    await vi.advanceTimersByTimeAsync(6000)
    expect(fetcher).toHaveBeenCalledTimes(1)

    setVisibility('visible')
    dispatchVisibilityChange()
    expect(fetcher).toHaveBeenCalledTimes(2)
  })

  it('enabled() 返回 false 时不请求，变为 true 后恢复请求', async () => {
    let allowed = false
    const fetcher = sequentialFetch([{ ok: true }])
    const polling = useResmonPolling<Sample>({ fetcher, onData: vi.fn(), enabled: () => allowed })

    polling.start()
    await vi.advanceTimersByTimeAsync(6000)
    expect(fetcher).not.toHaveBeenCalled()

    allowed = true
    await vi.advanceTimersByTimeAsync(3000)
    expect(fetcher).toHaveBeenCalledTimes(1)
  })

  it('上一次请求未返回时跳过本次请求', async () => {
    // 用对象持有 resolve，避免 TS 把闭包里才赋值的变量缩窄为 null。
    const pending: { resolve?: (value: Sample) => void } = {}
    const fetcher = vi.fn<FetcherArgs, Promise<Sample>>()
      .mockImplementationOnce(
        () =>
          new Promise<Sample>((resolve) => {
            pending.resolve = resolve
          }),
      )
      .mockResolvedValueOnce({ ok: true })
    const onData = vi.fn()
    const polling = useResmonPolling<Sample>({ fetcher, onData })

    polling.start()
    await vi.advanceTimersByTimeAsync(6000)
    expect(fetcher).toHaveBeenCalledTimes(1)

    pending.resolve?.({ ok: true })
    await flush()
    expect(onData).toHaveBeenCalledTimes(1)

    await vi.advanceTimersByTimeAsync(3000)
    expect(fetcher).toHaveBeenCalledTimes(2)
    await flush()
    expect(onData).toHaveBeenCalledTimes(2)
  })

  it('stop() 中止进行中的请求，且不把中止记为错误', async () => {
    const signals: AbortSignal[] = []
    const fetcher = vi.fn<FetcherArgs, Promise<Sample>>().mockImplementation(
      (signal) =>
        new Promise<Sample>((_, reject) => {
          signals.push(signal as AbortSignal)
          signal?.addEventListener('abort', () => reject(new Error('aborted')))
        }),
    )
    const polling = useResmonPolling<Sample>({ fetcher, onData: vi.fn() })

    polling.start()
    expect(fetcher).toHaveBeenCalledTimes(1)
    polling.stop()
    await flush()
    expect(signals[0].aborted).toBe(true)
    expect(polling.error.value).toBe('')
  })

  it('在作用域内 start() 时注册清理：作用域销毁后中止请求且不再轮询', async () => {
    const signals: AbortSignal[] = []
    const fetcher = vi.fn<FetcherArgs, Promise<Sample>>().mockImplementation(
      (signal) =>
        new Promise<Sample>((_, reject) => {
          signals.push(signal as AbortSignal)
          signal?.addEventListener('abort', () => reject(new Error('aborted')))
        }),
    )
    const scope = effectScope()
    scope.run(() => {
      useResmonPolling<Sample>({ fetcher, onData: vi.fn() }).start()
    })
    expect(fetcher).toHaveBeenCalledTimes(1)

    scope.stop()
    await flush()
    expect(signals[0].aborted).toBe(true)
    await vi.advanceTimersByTimeAsync(6000)
    expect(fetcher).toHaveBeenCalledTimes(1)
  })
})
