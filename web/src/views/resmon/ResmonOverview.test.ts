import { describe, it, expect, vi } from 'vitest'
import { mount, type VueWrapper } from '@vue/test-utils'
import ResmonOverview from './ResmonOverview.vue'
import type { ResmonDetail, ResmonNic } from '../../api/resmon'

// 概览面板只通过 props 接收数据；这里仍然隔离接口模块，防止误触真实网络。
vi.mock('../../api/resmon', () => ({
  getResmonSummary: vi.fn(),
  getResmonProcesses: vi.fn(),
}))

/** 单位换算常量。 */
const MiB = 1024 ** 2
const GiB = 1024 ** 3

/** 构造一份完整的资源详情；overrides 覆盖部分字段。 */
function makeDetail(overrides: Partial<ResmonDetail> = {}): ResmonDetail {
  return {
    hostname: 'nas',
    // 1 天 2 小时 3 分 4 秒。
    uptimeSec: 93784,
    ratesValid: true,
    cpu: { model: 'Intel N100', sockets: 1, cores: 4, threads: 4 },
    cpuTimes: { usage: 23.456, user: 10.1, system: 8.2, iowait: 3.3, other: 1.8 },
    load1: 0.52,
    load5: 0.31,
    load15: 0.18,
    mem: {
      total: 8 * GiB,
      used: 3 * GiB,
      free: 4 * GiB,
      available: 5 * GiB,
      cached: 1.5 * GiB,
      buffers: 0.2 * GiB,
      swapTotal: 2 * GiB,
      swapUsed: 0.5 * GiB,
      swapFree: 1.5 * GiB,
    },
    disks: [
      {
        device: '/dev/sda1',
        mount: '/',
        total: 100 * GiB,
        used: 40 * GiB,
        readBps: MiB,
        writeBps: 512 * 1024,
        busyPct: 12.5,
        tracked: true,
      },
      {
        device: '/dev/mapper/vg-lv',
        mount: '/data',
        total: 500 * GiB,
        used: 250 * GiB,
        readBps: 0,
        writeBps: 0,
        busyPct: 0,
        tracked: false,
      },
    ],
    networks: [
      { name: 'eth0', receive: 2048, transmit: 1024, rxBytes: 1e9, txBytes: 2e9, virtual: false },
      { name: 'eth1', receive: 1024, transmit: 1024, rxBytes: 3e9, txBytes: 4e9, virtual: false },
    ],
    temperatures: [{ name: 'coretemp', celsius: 42.5 }],
    ...overrides,
  }
}

/** 挂载概览面板。 */
function mountOverview(detail: ResmonDetail | null): VueWrapper<any> {
  return mount(ResmonOverview, { props: { detail } })
}

describe('ResmonOverview', () => {
  it('渲染主机名、运行时间、CPU、内存、网络与磁盘速率；磁盘表每盘一行', () => {
    const wrapper = mountOverview(makeDetail())
    expect(wrapper.find('[data-testid="overview-hostname"]').text()).toBe('nas')
    expect(wrapper.find('[data-testid="overview-uptime"]').text()).toBe('1天 2时 3分')
    expect(wrapper.find('[data-testid="overview-cpu-usage"]').text()).toBe('23.5%')
    expect(wrapper.find('[data-testid="overview-cpu-temp"]').text()).toBe('42.5 °C')
    expect(wrapper.find('[data-testid="overview-memory"]').text()).toBe('3.0 GB / 8.0 GB')
    expect(wrapper.find('[data-testid="overview-memory-pct"]').text()).toBe('37.5%')
    // 多张网卡的速率合计：接收 2048 + 1024，发送 1024 + 1024。
    expect(wrapper.find('[data-testid="overview-net-receive"]').text()).toBe('3.0 KB/s')
    expect(wrapper.find('[data-testid="overview-net-transmit"]').text()).toBe('2.0 KB/s')
    // 负载（1 / 5 / 15 分钟）并入概览卡片。
    expect(wrapper.find('[data-testid="overview-load"]').text()).toBe('0.52 / 0.31 / 0.18')
    // 磁盘速率只合计被跟踪的磁盘。
    expect(wrapper.find('[data-testid="overview-disk-read"]').text()).toBe('1.0 MB/s')
    expect(wrapper.find('[data-testid="overview-disk-write"]').text()).toBe('512.0 KB/s')

    const rows = wrapper.findAll('[data-testid="disk-row"]')
    expect(rows).toHaveLength(2)
    expect(rows[0].find('[data-testid="disk-device"]').text()).toBe('/dev/sda1')
    expect(rows[0].find('[data-testid="disk-mount"]').text()).toBe('/')
    expect(rows[0].find('[data-testid="disk-capacity"]').text()).toBe('40.0 GB / 100.0 GB')
    expect(rows[0].find('[data-testid="disk-read"]').text()).toBe('1.0 MB/s')
    expect(rows[0].find('[data-testid="disk-write"]').text()).toBe('512.0 KB/s')
    expect(rows[0].find('[data-testid="disk-busy"]').text()).toBe('12.5%')
    expect(rows[1].find('[data-testid="disk-mount"]').text()).toBe('/data')
    expect(rows[1].find('[data-testid="disk-capacity"]').text()).toBe('250.0 GB / 500.0 GB')
  })

  it('ratesValid 为 false 时速率与占比显示「—」而不是 0；容量照常显示', () => {
    const wrapper = mountOverview(
      makeDetail({
        ratesValid: false,
        cpuTimes: { usage: 0, user: 0, system: 0, iowait: 0, other: 0 },
        disks: [
          { device: '/dev/sda1', mount: '/', total: 100 * GiB, used: 40 * GiB, readBps: 0, writeBps: 0, busyPct: 0, tracked: true },
        ],
        networks: [{ name: 'eth0', receive: 0, transmit: 0, rxBytes: 1e9, txBytes: 2e9, virtual: false }],
      }),
    )
    expect(wrapper.find('[data-testid="overview-cpu-usage"]').text()).toBe('—')
    expect(wrapper.find('[data-testid="overview-net-receive"]').text()).toBe('—')
    expect(wrapper.find('[data-testid="overview-net-transmit"]').text()).toBe('—')
    expect(wrapper.find('[data-testid="overview-disk-read"]').text()).toBe('—')
    expect(wrapper.find('[data-testid="overview-disk-write"]').text()).toBe('—')
    const row = wrapper.find('[data-testid="disk-row"]')
    expect(row.find('[data-testid="disk-read"]').text()).toBe('—')
    expect(row.find('[data-testid="disk-write"]').text()).toBe('—')
    expect(row.find('[data-testid="disk-busy"]').text()).toBe('—')
    // 内存容量与磁盘容量不是速率，不受基线影响。
    expect(wrapper.find('[data-testid="overview-memory"]').text()).toBe('3.0 GB / 8.0 GB')
    expect(wrapper.find('[data-testid="overview-memory-pct"]').text()).toBe('37.5%')
    expect(row.find('[data-testid="disk-capacity"]').text()).toBe('40.0 GB / 100.0 GB')
    // 运行时间与温度也不依赖基线。
    expect(wrapper.find('[data-testid="overview-uptime"]').text()).toBe('1天 2时 3分')
    expect(wrapper.find('[data-testid="overview-cpu-temp"]').text()).toBe('42.5 °C')
  })

  it('磁盘 tracked 为 false 时该行的读速、写速与繁忙显示「—」', () => {
    const wrapper = mountOverview(makeDetail())
    const row = wrapper.findAll('[data-testid="disk-row"]')[1]
    expect(row.find('[data-testid="disk-read"]').text()).toBe('—')
    expect(row.find('[data-testid="disk-write"]').text()).toBe('—')
    expect(row.find('[data-testid="disk-busy"]').text()).toBe('—')
    // 容量列照常显示。
    expect(row.find('[data-testid="disk-capacity"]').text()).toBe('250.0 GB / 500.0 GB')
    // 顶部磁盘卡片只合计被跟踪的磁盘，所以仍是 1.0 MB/s。
    expect(wrapper.find('[data-testid="overview-disk-read"]').text()).toBe('1.0 MB/s')
  })

  it('运行时间不足一天时省略「天」', () => {
    const wrapper = mountOverview(makeDetail({ uptimeSec: 2 * 3600 + 3 * 60 }))
    expect(wrapper.find('[data-testid="overview-uptime"]').text()).toBe('2时 3分')
  })

  it('网络卡片的合计只累加物理网卡，虚拟网卡（docker0、veth）的流量不计入', () => {
    // 容器间流量会同时出现在 veth 与网桥上，与物理网卡重复；合计若把它们加进去会被放大数倍。
    const wrapper = mountOverview(
      makeDetail({
        networks: [
          { name: 'eth0', receive: 2048, transmit: 1024, rxBytes: 0, txBytes: 0, virtual: false },
          { name: 'eth1', receive: 1024, transmit: 1024, rxBytes: 0, txBytes: 0, virtual: false },
          { name: 'docker0', receive: 100 * MiB, transmit: 100 * MiB, rxBytes: 0, txBytes: 0, virtual: true },
          { name: 'veth1a2b3c', receive: MiB, transmit: MiB, rxBytes: 0, txBytes: 0, virtual: true },
        ],
      }),
    )
    expect(wrapper.find('[data-testid="overview-net-receive"]').text()).toBe('3.0 KB/s')
    expect(wrapper.find('[data-testid="overview-net-transmit"]').text()).toBe('2.0 KB/s')
    // 负载（1 / 5 / 15 分钟）并入概览卡片。
    expect(wrapper.find('[data-testid="overview-load"]').text()).toBe('0.52 / 0.31 / 0.18')
  })

  it('一张物理网卡都没有时网络合计显示「—」，不退回去累加虚拟网卡', () => {
    const wrapper = mountOverview(
      makeDetail({
        networks: [
          { name: 'docker0', receive: 100 * MiB, transmit: 100 * MiB, rxBytes: 0, txBytes: 0, virtual: true },
          { name: 'tailscale0', receive: MiB, transmit: MiB, rxBytes: 0, txBytes: 0, virtual: true },
        ],
      }),
    )
    expect(wrapper.find('[data-testid="overview-net-receive"]').text()).toBe('—')
    expect(wrapper.find('[data-testid="overview-net-transmit"]').text()).toBe('—')
  })

  it('旧后端不带 virtual 字段时，网卡按物理网卡计入合计', () => {
    // 兼容：字段缺失（undefined）按物理处理，只有 virtual === true 才算虚拟。
    const legacyNetworks = [
      { name: 'eth0', receive: 2048, transmit: 1024, rxBytes: 0, txBytes: 0 },
      { name: 'eth1', receive: 1024, transmit: 1024, rxBytes: 0, txBytes: 0 },
    ] as ResmonNic[]
    const wrapper = mountOverview(makeDetail({ networks: legacyNetworks }))
    expect(wrapper.find('[data-testid="overview-net-receive"]').text()).toBe('3.0 KB/s')
    expect(wrapper.find('[data-testid="overview-net-transmit"]').text()).toBe('2.0 KB/s')
    // 负载（1 / 5 / 15 分钟）并入概览卡片。
    expect(wrapper.find('[data-testid="overview-load"]').text()).toBe('0.52 / 0.31 / 0.18')
  })

  it('CPU 最高温度不低于 65°C 用警告类名、不低于 75°C 用危险类名', () => {
    const mountWithTemp = (celsius: number) =>
      mountOverview(makeDetail({ temperatures: [{ name: 'coretemp', celsius }] }))
      .find('[data-testid="overview-cpu-temp"]')
    expect(mountWithTemp(64.9).classes()).not.toContain('threshold-warn')
    expect(mountWithTemp(65).classes()).toContain('threshold-warn')
    expect(mountWithTemp(66).classes()).toContain('threshold-warn')
    expect(mountWithTemp(66).classes()).not.toContain('threshold-danger')
    expect(mountWithTemp(75).classes()).toContain('threshold-danger')
    expect(mountWithTemp(76).classes()).toContain('threshold-danger')
    // 多个传感器取最高值决定颜色。
    const multi = mountOverview(
      makeDetail({ temperatures: [{ name: 'a', celsius: 40 }, { name: 'b', celsius: 80 }] }),
    )
    expect(multi.find('[data-testid="overview-cpu-temp"]').classes()).toContain('threshold-danger')
    expect(multi.find('[data-testid="overview-cpu-temp"]').text()).toBe('80.0 °C')
  })

  it('磁盘繁忙不低于 70% 用警告类名、不低于 90% 用危险类名', () => {
    const mountWithBusy = (busyPct: number) =>
      mountOverview(makeDetail({ disks: [{ ...makeDetail().disks[0], busyPct }] }))
        .find('[data-testid="disk-busy"]')
    expect(mountWithBusy(69.9).classes()).not.toContain('threshold-warn')
    expect(mountWithBusy(70).classes()).toContain('threshold-warn')
    expect(mountWithBusy(75).classes()).toContain('threshold-warn')
    expect(mountWithBusy(75).classes()).not.toContain('threshold-danger')
    expect(mountWithBusy(90).classes()).toContain('threshold-danger')
    expect(mountWithBusy(95).classes()).toContain('threshold-danger')
  })

  it('没有温度传感器时最高温度显示「—」且不带阈值类名', () => {
    const wrapper = mountOverview(makeDetail({ temperatures: [] }))
    const temp = wrapper.find('[data-testid="overview-cpu-temp"]')
    expect(temp.text()).toBe('—')
    expect(temp.classes()).not.toContain('threshold-warn')
    expect(temp.classes()).not.toContain('threshold-danger')
  })

  it('detail 为 null 时显示加载提示而不是零值', () => {
    const wrapper = mountOverview(null)
    expect(wrapper.find('[data-testid="overview-hostname"]').text()).toBe('—')
    expect(wrapper.find('[data-testid="overview-cpu-usage"]').text()).toBe('—')
    expect(wrapper.find('[data-testid="overview-memory"]').text()).toBe('—')
    expect(wrapper.text()).toContain('加载中')
    expect(wrapper.findAll('[data-testid="disk-row"]')).toHaveLength(0)
  })
})
