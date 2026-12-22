/**
 * 设备管理 API 封装：与后端 /api/v1/device/* 的 JSON 字段保持一致。
 */
import { api } from './client'

/** 主机基础信息（MemTotal 单位字节，UptimeSec 单位秒）。 */
export interface SystemInfo {
  hostname: string
  osName: string
  osVersion: string
  kernel: string
  arch: string
  cpuModel: string
  serial: string
  cpuCores: number
  memTotal: number
  uptimeSec: number
}

/** 块设备信息（Size 单位字节，UsagePercent 0-100）。 */
export interface StorageDevice {
  name: string
  kname: string
  path: string
  type: string
  fstype: string
  mountpoint: string
  model: string
  serial: string
  size: number
  usagePercent: number
}

/** 网卡及其地址。 */
export interface NetworkInterface {
  name: string
  mac: string
  up: boolean
  ipv4: string[]
  ipv6: string[]
}

/** 系统网络信息。 */
export interface NetworkInfo {
  interfaces: NetworkInterface[]
  gateway: string
  dns: string[]
}

/** 网络配置请求体；mode 为 dhcp 或 static。 */
export interface NetworkConfig {
  mode: 'dhcp' | 'static'
  address?: string
  gateway?: string
  dns?: string[]
}

/** 传感器读数（kind: temperature/fan/voltage）。 */
export interface SensorReading {
  name: string
  kind: string
  unit: string
  value: number
}

/** USB 设备。 */
export interface USBDevice {
  bus: string
  address: string
  vendorId: string
  productId: string
  product: string
  manufacturer: string
}

/** 串口设备。 */
export interface SerialDevice {
  name: string
  path: string
}

/** 外设汇总。 */
export interface Peripherals {
  usb: USBDevice[]
  serial: SerialDevice[]
}

/** 获取主机基础信息。 */
export async function getDeviceInfo(): Promise<SystemInfo> {
  return api<SystemInfo>('GET', '/api/v1/device/info')
}

/** 获取块设备列表（后端包裹在 devices 字段中）。 */
export async function getStorage(): Promise<StorageDevice[]> {
  const resp = await api<{ devices: StorageDevice[] }>('GET', '/api/v1/device/storage')
  return resp.devices ?? []
}

/** 挂载块设备到指定挂载点（仅管理员）。 */
export async function mountStorage(device: string, mountpoint: string): Promise<void> {
  await api<void>('POST', '/api/v1/device/storage/mount', { device, mountpoint })
}

/** 卸载指定挂载点（仅管理员）。 */
export async function unmountStorage(mountpoint: string): Promise<void> {
  await api<void>('POST', '/api/v1/device/storage/unmount', { mountpoint })
}

/** 获取网络信息。 */
export async function getNetwork(): Promise<NetworkInfo> {
  return api<NetworkInfo>('GET', '/api/v1/device/network')
}

/** 修改指定网卡的 IPv4 配置（仅管理员）。 */
export async function updateNetwork(iface: string, cfg: NetworkConfig): Promise<void> {
  await api<void>('PATCH', `/api/v1/device/network/${encodeURIComponent(iface)}`, cfg)
}

/** 获取传感器读数（后端包裹在 sensors 字段中）。 */
export async function getSensors(): Promise<SensorReading[]> {
  const resp = await api<{ sensors: SensorReading[] }>('GET', '/api/v1/device/sensors')
  return resp.sensors ?? []
}

/** 获取 USB 与串口外设。 */
export async function getPeripherals(): Promise<Peripherals> {
  return api<Peripherals>('GET', '/api/v1/device/peripherals')
}
