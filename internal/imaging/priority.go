package imaging

import (
	"container/list"
	"context"
	"sync"
)

// PriorityGate serializes shared native/memory work. Its zero value is ready to
// use. Visible waiters precede background waiters; each class is FIFO. It never
// starts goroutines, and canceled requests are removed before Acquire returns.
type PriorityGate struct {
	mu         sync.Mutex
	active     bool
	visible    list.List
	background list.List
}

type gateWaiter struct {
	ready   chan struct{}
	granted bool
}

func (g *PriorityGate) Acquire(ctx context.Context, visible bool) (release func(), err error) {
	g.mu.Lock()
	if err := ctx.Err(); err != nil {
		g.mu.Unlock()
		return nil, err
	}
	if !g.active {
		g.active = true
		g.mu.Unlock()
		return g.releaseFunc(), nil
	}
	queue := &g.background
	if visible {
		queue = &g.visible
	}
	waiter := &gateWaiter{ready: make(chan struct{})}
	element := queue.PushBack(waiter)
	g.mu.Unlock()
	select {
	case <-waiter.ready:
	case <-ctx.Done():
	}
	g.mu.Lock()
	if err := ctx.Err(); err != nil {
		if waiter.granted {
			g.next()
		} else {
			queue.Remove(element)
		}
		g.mu.Unlock()
		return nil, err
	}
	g.mu.Unlock()
	return g.releaseFunc(), nil
}

func (g *PriorityGate) releaseFunc() func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			g.mu.Lock()
			defer g.mu.Unlock()
			g.next()
		})
	}
}

// next transfers ownership while mu is held, so new arrivals cannot bypass
// waiters that have already been granted the slot.
func (g *PriorityGate) next() {
	queue := &g.visible
	if queue.Len() == 0 {
		queue = &g.background
	}
	if element := queue.Front(); element != nil {
		waiter := queue.Remove(element).(*gateWaiter)
		waiter.granted = true
		close(waiter.ready)
	} else {
		g.active = false
	}
}
