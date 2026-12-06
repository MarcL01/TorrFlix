// Package events is a tiny in-process pub/sub broker feeding the SSE endpoint.
package events

import "sync"

// Event is a named payload.
type Event struct {
	Name string
	Data any
}

// Broker fans events out to subscribers. Slow subscribers drop events rather than block.
type Broker struct {
	mu   sync.RWMutex
	subs map[chan Event]struct{}
}

func NewBroker() *Broker { return &Broker{subs: map[chan Event]struct{}{}} }

// Publish delivers to all subscribers without blocking.
func (b *Broker) Publish(name string, data any) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	for ch := range b.subs {
		select {
		case ch <- Event{name, data}:
		default:
		}
	}
}

// Subscribe returns a channel and a cancel function.
func (b *Broker) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, 256)
	b.mu.Lock()
	b.subs[ch] = struct{}{}
	b.mu.Unlock()
	return ch, func() {
		b.mu.Lock()
		if _, ok := b.subs[ch]; ok {
			delete(b.subs, ch)
			close(ch)
		}
		b.mu.Unlock()
	}
}
