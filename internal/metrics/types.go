// Package metrics 实现主机状态采样（CPU/内存/磁盘/网络/温度）、实时广播 Hub 与分钟级历史聚合。
package metrics

// Snapshot 是单次采样得到的完整主机状态快照（JSON 字段供前端与 WebSocket 使用）。
type Snapshot struct {
	Ts           int64         `json:"ts"`
	CPUUsage     float64       `json:"cpuUsage"`
	Load1        float64       `json:"load1"`
	Load5        float64       `json:"load5"`
	Load15       float64       `json:"load15"`
	MemTotal     uint64        `json:"memTotal"`
	MemUsed      uint64        `json:"memUsed"`
	MemAvailable uint64        `json:"memAvailable"`
	SwapTotal    uint64        `json:"swapTotal"`
	SwapUsed     uint64        `json:"swapUsed"`
	Disks        []DiskUsage   `json:"disks"`
	Networks     []NetUsage    `json:"networks"`
	Temperatures []Temperature `json:"temperatures"`
	UptimeSec    uint64        `json:"uptimeSec"`
	ProcessCount int           `json:"processCount"`
}

// DiskUsage 描述一个文件系统挂载点的容量与读写速率（字节/秒）。
type DiskUsage struct {
	Device   string  `json:"device"`
	Mount    string  `json:"mount"`
	Total    uint64  `json:"total"`
	Used     uint64  `json:"used"`
	ReadBps  float64 `json:"readBps"`
	WriteBps float64 `json:"writeBps"`
}

// NetUsage 描述一张网卡的接收/发送速率（字节/秒）。
type NetUsage struct {
	Name  string  `json:"name"`
	RxBps float64 `json:"rxBps"`
	TxBps float64 `json:"txBps"`
}

// Temperature 描述一个温度传感器读数（摄氏度）。
type Temperature struct {
	Name    string  `json:"name"`
	Celsius float64 `json:"celsius"`
}
