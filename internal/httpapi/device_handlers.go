package httpapi

import (
	"errors"
	"log"
	"net/http"
	"strings"

	"osdir/internal/platform"
)

// deviceMountRequest 是 POST /device/storage/mount 请求体。
type deviceMountRequest struct {
	Device     string `json:"device"`
	Mountpoint string `json:"mountpoint"`
}

// deviceUnmountRequest 是 POST /device/storage/unmount 请求体。
type deviceUnmountRequest struct {
	Mountpoint string `json:"mountpoint"`
}

// deviceNetworkRequest 是 PATCH /device/network/{iface} 请求体。
type deviceNetworkRequest struct {
	Mode    string   `json:"mode"`
	Address string   `json:"address"`
	Gateway string   `json:"gateway"`
	DNS     []string `json:"dns"`
}

// handleDeviceInfo 返回主机基础信息（GET /device/info）。
func (s *Server) handleDeviceInfo(w http.ResponseWriter, r *http.Request) {
	info, err := s.platform.SystemInfo(r.Context())
	if err != nil {
		log.Printf("device info: %v", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	writeJSON(w, http.StatusOK, info)
}

// handleDeviceStorage 返回块设备列表（GET /device/storage）。
func (s *Server) handleDeviceStorage(w http.ResponseWriter, r *http.Request) {
	devices, err := s.platform.StorageDevices(r.Context())
	if err != nil {
		log.Printf("device storage: %v", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	if devices == nil {
		devices = []platform.StorageDevice{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": devices})
}

// handleDeviceNetwork 返回网卡、网关与 DNS（GET /device/network）。
func (s *Server) handleDeviceNetwork(w http.ResponseWriter, r *http.Request) {
	info, err := s.platform.NetworkInfo(r.Context())
	if err != nil {
		log.Printf("device network: %v", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	writeJSON(w, http.StatusOK, normalizeNetworkInfo(info))
}

// normalizeNetworkInfo 保证切片字段序列化为 [] 而不是 null。
func normalizeNetworkInfo(info platform.NetworkInfo) platform.NetworkInfo {
	if info.Interfaces == nil {
		info.Interfaces = []platform.NetworkInterface{}
	}
	for i := range info.Interfaces {
		if info.Interfaces[i].IPv4 == nil {
			info.Interfaces[i].IPv4 = []string{}
		}
		if info.Interfaces[i].IPv6 == nil {
			info.Interfaces[i].IPv6 = []string{}
		}
	}
	if info.DNS == nil {
		info.DNS = []string{}
	}
	return info
}

// handleDeviceSensors 返回传感器读数（GET /device/sensors）。
func (s *Server) handleDeviceSensors(w http.ResponseWriter, r *http.Request) {
	readings, err := s.platform.Sensors(r.Context())
	if err != nil {
		log.Printf("device sensors: %v", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	if readings == nil {
		readings = []platform.SensorReading{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"sensors": readings})
}

// handleDevicePeripherals 返回 USB 与串口外设（GET /device/peripherals）。
func (s *Server) handleDevicePeripherals(w http.ResponseWriter, r *http.Request) {
	periph, err := s.platform.Peripherals(r.Context())
	if err != nil {
		log.Printf("device peripherals: %v", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	if periph.USB == nil {
		periph.USB = []platform.USBDevice{}
	}
	if periph.Serial == nil {
		periph.Serial = []platform.SerialDevice{}
	}
	writeJSON(w, http.StatusOK, periph)
}

// handleDeviceMount 挂载块设备（POST /device/storage/mount，仅管理员）。
func (s *Server) handleDeviceMount(w http.ResponseWriter, r *http.Request) {
	var req deviceMountRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	// 第一层快速校验设备路径格式；挂载点白名单与符号链接检查由平台适配器完成。
	if !isValidDeviceRequestPath(req.Device) || strings.TrimSpace(req.Mountpoint) == "" {
		writeError(w, http.StatusBadRequest, "DEVICE_INVALID", "invalid device or mountpoint")
		return
	}
	if err := s.platform.Mount(r.Context(), req.Device, req.Mountpoint); err != nil {
		if errors.Is(err, platform.ErrInvalid) {
			writeError(w, http.StatusBadRequest, "DEVICE_INVALID", "invalid device or mountpoint")
			return
		}
		log.Printf("device mount: %v", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	s.auditFromRequest(r, "device.mount", req.Device+" -> "+req.Mountpoint, "ok", "")
	w.WriteHeader(http.StatusNoContent)
}

// handleDeviceUnmount 卸载挂载点（POST /device/storage/unmount，仅管理员）。
func (s *Server) handleDeviceUnmount(w http.ResponseWriter, r *http.Request) {
	var req deviceUnmountRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Mountpoint) == "" {
		writeError(w, http.StatusBadRequest, "DEVICE_INVALID", "invalid mountpoint")
		return
	}
	if err := s.platform.Unmount(r.Context(), req.Mountpoint); err != nil {
		if errors.Is(err, platform.ErrInvalid) {
			writeError(w, http.StatusBadRequest, "DEVICE_INVALID", "invalid mountpoint")
			return
		}
		log.Printf("device unmount: %v", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	s.auditFromRequest(r, "device.unmount", req.Mountpoint, "ok", "")
	w.WriteHeader(http.StatusNoContent)
}

// handleDeviceNetworkUpdate 修改网卡 IPv4 配置（PATCH /device/network/{iface}，仅管理员）。
func (s *Server) handleDeviceNetworkUpdate(w http.ResponseWriter, r *http.Request) {
	var req deviceNetworkRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	iface := r.PathValue("iface")
	cfg := platform.NetworkConfig{
		Mode:    req.Mode,
		Address: req.Address,
		Gateway: req.Gateway,
		DNS:     req.DNS,
	}
	if err := s.platform.ConfigureNetwork(r.Context(), iface, cfg); err != nil {
		if errors.Is(err, platform.ErrInvalid) {
			writeError(w, http.StatusBadRequest, "NETWORK_INVALID", "invalid network configuration")
			return
		}
		log.Printf("device network update: %v", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	s.auditFromRequest(r, "device.network.update", iface+" mode="+req.Mode, "ok", "")
	w.WriteHeader(http.StatusNoContent)
}

// isValidDeviceRequestPath 做 HTTP 层的设备路径快速校验：必须以 /dev/ 开头，
// 长度大于前缀，且不含 ..、NUL 或空白字符（平台适配器还会做更严格校验）。
func isValidDeviceRequestPath(device string) bool {
	if !strings.HasPrefix(device, "/dev/") || len(device) <= len("/dev/") {
		return false
	}
	if strings.Contains(device, "..") || strings.ContainsAny(device, "\x00 \t\r\n") {
		return false
	}
	return true
}
