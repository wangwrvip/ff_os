import { describe, it, expect, vi } from 'vitest'
import { mount, type VueWrapper } from '@vue/test-utils'
import ResmonNetwork from './ResmonNetwork.vue'
import { isPhysicalNic } from './resmonFormat'
import type { ResmonDetail, ResmonNic } from '../../api/resmon'

// 网络面板只通过 props 接收数据；这里仍然隔离接口模块，防止误触真实网络。
vi.mock('../../api/resmon', () => ({
  getResmonSummary: vi.fn(),
  getResmonProcesses: vi.fn(),
}))

/** 单位换算常量。 */
const MiB = 1024 ** 2

/** 构造一张网卡；virtual 默认为 false（物理网卡）。 */
function nic(name: string, receive: number, transmit: number, virtual = false): ResmonNic {
  return { name, receive, transmit, rxBytes: 0, txBytes: 0, virtual }
}

/** 构造一份只关心 networks 的资源详情；overrides 覆盖部分字段。 */
function makeDetail(networks: ResmonNic[], overrides: Partial<ResmonDetail> = {}): ResmonDetail {
  return {
    hostname: 'nas',
    uptimeSec: 1,
    ratesValid: true,
    cpu: { model: '', sockets: 0, cores: 0, threads: 0 },
    cpuTimes: { usage: 0, user: 0, system: 0, iowait: 0, other: 0 },
    load1: 0,
    load5: 0,
    load15: 0,
    mem: { total: 0, used: 0, free: 0, available: 0, cached: 0, buffers: 0, swapTotal: 0, swapUsed: 0, swapFree: 0 },
    disks: [],
    networks,
    temperatures: [],
    ...overrides,
  }
}

/** 挂载网络面板；曲线组件打桩，避免依赖 uPlot 渲染。 */
function mountNetwork(detail: ResmonDetail | null): VueWrapper<any> {
  return mount(ResmonNetwork, {
    props: { detail },
    global: { stubs: { ResmonLineChart: true } },
  })
}

/** 读取某张卡片里速率单元格的文本。 */
function cardRate(wrapper: VueWrapper<any>, key: string, direction: 'rx' | 'tx'): string {
  return wrapper.find(`[data-testid="nic-${direction}-${key}"]`).text()
}

/** 读取曲线组件（已打桩）当前收到的数据帧。 */
function chartFrame(wrapper: VueWrapper<any>): { valid: boolean; values: number[] } | null {
  return wrapper.findComponent({ name: 'ResmonLineChart' }).props('frame')
}

describe('ResmonNetwork', () => {
  it('「全部合计」只累加物理网卡；虚拟网卡保留卡片、标注「虚拟」并排在物理网卡之后', () => {
    // 故意把一张虚拟网卡放在最前面，验证排序。
    const wrapper = mountNetwork(
      makeDetail([
        nic('docker0', 100 * MiB, 100 * MiB, true),
        nic('eth0', 2048, 1024),
        nic('veth1a2b3c', MiB, MiB, true),
        nic('eth1', 1024, 1024),
      ]),
    )
    // 合计 = eth0 + eth1，不含 docker0 与 veth。
    expect(cardRate(wrapper, '__all__', 'rx')).toBe('3.0 KB/s')
    expect(cardRate(wrapper, '__all__', 'tx')).toBe('2.0 KB/s')
    // 卡片顺序：全部合计 → 物理（保持后端顺序）→ 虚拟（保持后端顺序）。
    const keys = wrapper.findAll('.nic-card').map((card) => card.attributes('data-testid'))
    expect(keys).toEqual([
      'nic-card-__all__',
      'nic-card-eth0',
      'nic-card-eth1',
      'nic-card-docker0',
      'nic-card-veth1a2b3c',
    ])
    expect(wrapper.find('[data-testid="nic-card-docker0"]').text()).toContain('虚拟')
    expect(wrapper.find('[data-testid="nic-card-veth1a2b3c"]').text()).toContain('虚拟')
    expect(wrapper.find('[data-testid="nic-card-eth0"]').text()).not.toContain('虚拟')
    // 曲线的「全部合计」序列也只含物理网卡。
    expect(chartFrame(wrapper)).toMatchObject({ valid: true, values: [3072, 2048] })
  })

  it('点击虚拟网卡卡片后曲线改为该网卡，速率照常显示', async () => {
    const wrapper = mountNetwork(makeDetail([nic('eth0', 2048, 1024), nic('docker0', 100 * MiB, 100 * MiB, true)]))
    await wrapper.find('[data-testid="nic-card-docker0"]').trigger('click')
    expect(wrapper.find('[data-testid="nic-card-docker0"]').classes()).toContain('active')
    expect(wrapper.find('[data-testid="network-chart-title"]').text()).toBe('docker0')
    expect(chartFrame(wrapper)).toMatchObject({ valid: true, values: [100 * MiB, 100 * MiB] })
    expect(cardRate(wrapper, 'docker0', 'rx')).toBe('100.0 MB/s')
  })

  it('一张物理网卡都没有时「全部合计」显示「—」且曲线不画，虚拟网卡仍显示各自速率', () => {
    const wrapper = mountNetwork(
      makeDetail([nic('docker0', 100 * MiB, 100 * MiB, true), nic('tailscale0', 1024, 1024, true)]),
    )
    expect(cardRate(wrapper, '__all__', 'rx')).toBe('—')
    expect(cardRate(wrapper, '__all__', 'tx')).toBe('—')
    expect(cardRate(wrapper, 'docker0', 'rx')).toBe('100.0 MB/s')
    expect(cardRate(wrapper, 'tailscale0', 'tx')).toBe('1.0 KB/s')
    expect(chartFrame(wrapper)).toMatchObject({ valid: false, values: [] })
  })

  it('ratesValid 为 false 时各卡片速率显示「—」', () => {
    const wrapper = mountNetwork(makeDetail([nic('eth0', 2048, 1024)], { ratesValid: false }))
    expect(cardRate(wrapper, '__all__', 'rx')).toBe('—')
    expect(cardRate(wrapper, 'eth0', 'tx')).toBe('—')
  })

  it('曲线传入速率格式的纵轴刻度函数与图例格式化函数', () => {
    const wrapper = mountNetwork(makeDetail([nic('eth0', 2048, 1024)]))
    const props = wrapper.findComponent({ name: 'ResmonLineChart' }).props()
    expect(props.formatAxis(3072)).toBe('3.0 KB/s')
    expect(props.formatValue(1024)).toBe('1.0 KB/s')
  })

  it('旧后端不带 virtual 字段时，网卡按物理网卡计入合计', () => {
    const legacyNetworks = [nic('eth0', 2048, 1024), nic('eth1', 1024, 1024)].map(
      ({ virtual: _ignored, ...rest }) => rest as ResmonNic,
    )
    const wrapper = mountNetwork(makeDetail(legacyNetworks))
    expect(cardRate(wrapper, '__all__', 'rx')).toBe('3.0 KB/s')
  })
})

describe('isPhysicalNic', () => {
  it('只有 virtual === true 才算虚拟；false 与字段缺失都按物理网卡处理', () => {
    expect(isPhysicalNic({ virtual: false })).toBe(true)
    expect(isPhysicalNic({})).toBe(true)
    expect(isPhysicalNic({ virtual: true })).toBe(false)
  })
})
