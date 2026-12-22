package metrics

import "sync"

// Hub 维护 WebSocket 订阅者并向所有订阅者广播最新快照。
// 每个订阅者使用缓冲为 1 的 channel；广播永不阻塞，缓冲满时丢弃旧值写入最新值。
type Hub struct {
	mu          sync.Mutex
	subscribers map[chan Snapshot]struct{}
}

// NewHub 创建广播中心。
func NewHub() *Hub {
	return &Hub{subscribers: make(map[chan Snapshot]struct{})}
}

// Subscribe 注册一个订阅者并返回只读接收 channel 与退订函数。
// 退订函数可重复调用；调用后 channel 被关闭并从 Hub 移除。
func (h *Hub) Subscribe() (<-chan Snapshot, func()) {
	ch := make(chan Snapshot, 1)
	h.mu.Lock()
	h.subscribers[ch] = struct{}{}
	h.mu.Unlock()
	var once sync.Once
	unsubscribe := func() {
		once.Do(func() {
			h.mu.Lock()
			if _, ok := h.subscribers[ch]; ok {
				delete(h.subscribers, ch)
				close(ch)
			}
			h.mu.Unlock()
		})
	}
	return ch, unsubscribe
}

// Publish 向所有订阅者非阻塞广播快照；某个订阅者缓冲已满时丢弃旧值并写入最新值。
func (h *Hub) Publish(snap Snapshot) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subscribers {
		select {
		case ch <- snap:
		default:
			// 缓冲满：丢弃旧值后尝试写入最新值（非阻塞）。
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- snap:
			default:
			}
		}
	}
}

// SubscriberCount 返回当前订阅者数量。
func (h *Hub) SubscriberCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subscribers)
}
