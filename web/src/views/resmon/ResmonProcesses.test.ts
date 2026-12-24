import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, type VueWrapper } from '@vue/test-utils'
import ResmonProcesses from './ResmonProcesses.vue'
import type { ResmonProcessList } from '../../api/resmon'

// 进程面板只通过 props 接收数据；这里仍然隔离接口模块，防止误触真实网络。
vi.mock('../../api/resmon', () => ({
  getResmonSummary: vi.fn(),
  getResmonProcesses: vi.fn(),
}))

/** 排序持久化使用的 localStorage 键（与实现一致）。 */
const SORT_KEY = 'ffos.resmon.processSort'

/** 单位换算常量。 */
const MiB = 1024 ** 2

/** 构造一份进程列表；overrides 覆盖部分字段。 */
function makeList(overrides: Partial<ResmonProcessList> = {}): ResmonProcessList {
  return {
    valid: true,
    processes: [
      { pid: 1, name: 'systemd', user: 'root', state: 'S', cpu: 0.5, memory: 10 * MiB, readBps: 0, writeBps: 0 },
      { pid: 420, name: 'node', user: 'alice', state: 'R', cpu: 12.3, memory: 300 * MiB, readBps: 1024, writeBps: 2048 },
      { pid: 421, name: 'Worker Pool', user: 'bob', state: 'D', cpu: 3.1, memory: 400 * MiB, readBps: 4096, writeBps: 0 },
      { pid: 422, name: 'zombie', user: 'root', state: 'Z', cpu: 0, memory: 1 * MiB, readBps: 0, writeBps: 0 },
      { pid: 423, name: 'stopped', user: 'root', state: 'T', cpu: 0, memory: 1 * MiB, readBps: 0, writeBps: 0 },
      { pid: 424, name: 'idle', user: 'root', state: 'I', cpu: 0, memory: 1 * MiB, readBps: 0, writeBps: 0 },
      { pid: 425, name: 'weird', user: 'root', state: 'X', cpu: 0, memory: 1 * MiB, readBps: 0, writeBps: 0 },
    ],
    ...overrides,
  }
}

/** 挂载进程面板。 */
function mountProcesses(list: ResmonProcessList | null): VueWrapper<any> {
  return mount(ResmonProcesses, { props: { list } })
}

/** 读取当前渲染各行 PID 单元格的文本顺序。 */
function pidOrder(wrapper: VueWrapper<any>): string[] {
  return wrapper.findAll('[data-testid="process-pid"]').map((cell) => cell.text())
}

describe('ResmonProcesses', () => {
  beforeEach(() => {
    localStorage.clear()
  })

  it('默认按 CPU 降序渲染，CPU 相同时按 PID 升序', () => {
    const wrapper = mountProcesses(makeList())
    expect(pidOrder(wrapper)).toEqual(['420', '421', '1', '422', '423', '424', '425'])
    // 默认排序方式不写入 localStorage（只有用户操作才持久化）。
    expect(localStorage.getItem(SORT_KEY)).toBeNull()
  })

  it('渲染名称、用户、CPU、内存与磁盘读写速率', () => {
    const wrapper = mountProcesses(makeList())
    const row = wrapper.find('[data-testid="process-row-420"]')
    expect(row.find('[data-testid="process-name"]').text()).toBe('node')
    expect(row.find('[data-testid="process-user"]').text()).toBe('alice')
    expect(row.find('[data-testid="process-cpu"]').text()).toBe('12.3%')
    expect(row.find('[data-testid="process-memory"]').text()).toBe('300.0 MB')
    expect(row.find('[data-testid="process-read"]').text()).toBe('1.0 KB/s')
    expect(row.find('[data-testid="process-write"]').text()).toBe('2.0 KB/s')
  })

  it('点击「内存」列头按内存降序，再点一次变升序', async () => {
    const wrapper = mountProcesses(makeList())
    await wrapper.find('[data-testid="sort-header-memory"]').trigger('click')
    expect(pidOrder(wrapper)).toEqual(['421', '420', '1', '422', '423', '424', '425'])
    await wrapper.find('[data-testid="sort-header-memory"]').trigger('click')
    expect(pidOrder(wrapper)).toEqual(['422', '423', '424', '425', '1', '420', '421'])
  })

  it('切换到其它列时按该列降序开始，并在表头标记排序方向', async () => {
    const wrapper = mountProcesses(makeList())
    // 用户列降序：root × 5（相同值按 PID 升序）、bob、alice。
    await wrapper.find('[data-testid="sort-header-user"]').trigger('click')
    expect(pidOrder(wrapper)).toEqual(['1', '422', '423', '424', '425', '421', '420'])
    // 排序方向按 ARIA 规范标记在列头单元格（th）上。
    expect(wrapper.find('[data-testid="sort-column-user"]').attributes('aria-sort')).toBe('descending')
    expect(wrapper.find('[data-testid="sort-column-cpu"]').attributes('aria-sort')).toBe('none')
  })

  it('名称列按字母序排序', async () => {
    const list: ResmonProcessList = {
      valid: true,
      processes: [
        { pid: 3, name: 'chrony', user: 'root', state: 'S', cpu: 0, memory: 1, readBps: 0, writeBps: 0 },
        { pid: 1, name: 'bash', user: 'root', state: 'S', cpu: 0, memory: 1, readBps: 0, writeBps: 0 },
        { pid: 2, name: 'auditd', user: 'root', state: 'S', cpu: 0, memory: 1, readBps: 0, writeBps: 0 },
      ],
    }
    const wrapper = mountProcesses(list)
    await wrapper.find('[data-testid="sort-header-name"]').trigger('click')
    expect(pidOrder(wrapper)).toEqual(['3', '1', '2'])
    await wrapper.find('[data-testid="sort-header-name"]').trigger('click')
    expect(pidOrder(wrapper)).toEqual(['2', '1', '3'])
  })

  it('排序方式写入 localStorage，重新挂载后沿用', async () => {
    const wrapper = mountProcesses(makeList())
    await wrapper.find('[data-testid="sort-header-memory"]').trigger('click')
    expect(JSON.parse(localStorage.getItem(SORT_KEY) ?? 'null')).toEqual({ key: 'memory', dir: 'desc' })
    await wrapper.find('[data-testid="sort-header-memory"]').trigger('click')
    expect(JSON.parse(localStorage.getItem(SORT_KEY) ?? 'null')).toEqual({ key: 'memory', dir: 'asc' })
    wrapper.unmount()

    const remounted = mountProcesses(makeList())
    expect(pidOrder(remounted)).toEqual(['422', '423', '424', '425', '1', '420', '421'])
    expect(remounted.find('[data-testid="sort-column-memory"]').attributes('aria-sort')).toBe('ascending')
  })

  it('localStorage 中的排序方式损坏时回退到默认排序且不报错', () => {
    localStorage.setItem(SORT_KEY, '{not json')
    expect(pidOrder(mountProcesses(makeList()))).toEqual(['420', '421', '1', '422', '423', '424', '425'])
    localStorage.setItem(SORT_KEY, JSON.stringify({ key: 'nope', dir: 'up' }))
    expect(pidOrder(mountProcesses(makeList()))).toEqual(['420', '421', '1', '422', '423', '424', '425'])
  })

  it('状态列显示中文，未知状态原样显示', () => {
    const wrapper = mountProcesses(makeList())
    const stateOf = (pid: number) => wrapper.find(`[data-testid="process-row-${pid}"] [data-testid="process-state"]`).text()
    expect(stateOf(420)).toBe('运行中')
    expect(stateOf(1)).toBe('睡眠')
    expect(stateOf(421)).toBe('不可中断睡眠')
    expect(stateOf(423)).toBe('已停止')
    expect(stateOf(422)).toBe('僵尸')
    expect(stateOf(424)).toBe('空闲')
    expect(stateOf(425)).toBe('X')
  })

  it('valid 为 false 时 CPU 与读写速率显示「—」，内存照常显示', () => {
    const wrapper = mountProcesses(makeList({ valid: false }))
    const row = wrapper.find('[data-testid="process-row-420"]')
    expect(row.find('[data-testid="process-cpu"]').text()).toBe('—')
    expect(row.find('[data-testid="process-read"]').text()).toBe('—')
    expect(row.find('[data-testid="process-write"]').text()).toBe('—')
    expect(row.find('[data-testid="process-memory"]').text()).toBe('300.0 MB')
  })

  it('表格中没有任何操作按钮（列头之外没有按钮，也没有「结束进程」）', () => {
    const wrapper = mountProcesses(makeList())
    expect(wrapper.findAll('tbody button')).toHaveLength(0)
    expect(wrapper.find('[data-testid="process-table"]').text()).not.toContain('结束')
    const columnLabels = ['名称', 'PID', '用户', '状态', 'CPU%', '内存', '磁盘读', '磁盘写']
    const buttonTexts = wrapper.findAll('thead button').map((button) => button.text())
    expect(buttonTexts).toEqual(columnLabels)
  })

  it('list 为 null 时显示加载提示；列表为空时显示空提示', () => {
    expect(mountProcesses(null).text()).toContain('加载中')
    const empty = mountProcesses({ valid: true, processes: [] })
    expect(empty.text()).toContain('没有进程')
    expect(empty.findAll('[data-testid^="process-row-"]')).toHaveLength(0)
  })
})
