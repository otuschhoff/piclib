package imaging

import (
	"container/list"
	"context"
	"fmt"
	"sync"
)

const MaxRenderWorkers = 128

// PriorityGate bounds shared work. Its zero value admits one worker. Visible
// waiters precede background waiters; each class is FIFO. Resizing never aborts
// admitted work, and canceled requests leave the queue before Acquire returns.
type PriorityGate struct {
	mu         sync.Mutex
	active     int
	limit      int
	visible    list.List
	background list.List
}

func (g *PriorityGate) SetLimit(limit int) error {
	if limit < 1 || limit > MaxRenderWorkers {
		return fmt.Errorf("render workers must be between 1 and %d", MaxRenderWorkers)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.limit = limit
	g.next()
	return nil
}

type gateWaiter struct {
	ready   chan struct{}
	granted bool
}

// TryAcquire admits spare-capacity work without queuing ahead of visible demand.
func (g *PriorityGate) TryAcquire() (func(), bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.active >= max(1, g.limit) || g.visible.Len() != 0 || g.background.Len() != 0 {
		return nil, false
	}
	g.active++
	return g.releaseFunc(), true
}

func (g *PriorityGate) Acquire(ctx context.Context, visible bool) (release func(), err error) {
	g.mu.Lock()
	if err := ctx.Err(); err != nil {
		g.mu.Unlock()
		return nil, err
	}
	if g.active < max(1, g.limit) {
		g.active++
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
			g.active--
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
			g.active--
			g.next()
		})
	}
}

// next grants free slots while mu is held, including after a live limit increase.
func (g *PriorityGate) next() {
	for g.active < max(1, g.limit) {
		queue := &g.visible
		if queue.Len() == 0 {
			queue = &g.background
		}
		element := queue.Front()
		if element == nil {
			return
		}
		waiter := queue.Remove(element).(*gateWaiter)
		g.active++
		waiter.granted = true
		close(waiter.ready)
	}
}
