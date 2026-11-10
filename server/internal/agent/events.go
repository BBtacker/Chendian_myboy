package agent

import "sync"

// eventSub 订阅记录
type eventSub struct {
	id   int
	fn   func(payload any)
	open bool
}

// EventBus 简化的类型化事件总线（借鉴 Cordis 事件机制）。
// 插件可订阅事件并返回撤销函数；内核负责在卸载时撤销副作用。
type EventBus struct {
	mu   sync.RWMutex
	nxt  int
	subs map[string][]*eventSub
}

func NewEventBus() *EventBus {
	return &EventBus{subs: map[string][]*eventSub{}}
}

// On 订阅事件，返回撤销函数（可安全多次调用）。
func (b *EventBus) On(name string, fn func(payload any)) func() {
	b.mu.Lock()
	b.nxt++
	id := b.nxt
	b.subs[name] = append(b.subs[name], &eventSub{id: id, fn: fn, open: true})
	b.mu.Unlock()
	return func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		for _, s := range b.subs[name] {
			if s.id == id {
				s.open = false
				break
			}
		}
	}
}

// Emit 发布事件：仅通知仍开启的订阅者，逆序（后订先收）执行。
func (b *EventBus) Emit(name string, payload any) {
	b.mu.RLock()
	list := append([]*eventSub{}, b.subs[name]...)
	b.mu.RUnlock()
	for i := len(list) - 1; i >= 0; i-- {
		s := list[i]
		b.mu.RLock()
		open := s.open
		b.mu.RUnlock()
		if open {
			s.fn(payload)
		}
	}
}
