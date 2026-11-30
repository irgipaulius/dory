// Package gate limits how many translations run at once and how many wait.
package gate

import (
	"context"
	"errors"
	"sync"
)

// ErrFull means the wait queue is already at its cap.
var ErrFull = errors.New("queue full")

// Gate is a semaphore plus a bounded wait queue.
type Gate struct {
	mu       sync.Mutex
	inflight int
	queued   int
	maxIn    int
	maxQ     int
	waiters  []chan struct{}
}

// New returns a gate. maxIn is the worker thread count. maxQ is the wait cap.
func New(maxIn, maxQ int) *Gate {
	if maxIn < 1 {
		maxIn = 1
	}
	if maxQ < 0 {
		maxQ = 0
	}
	return &Gate{maxIn: maxIn, maxQ: maxQ}
}

// SetLimits updates the caps. In-flight work is left alone.
func (g *Gate) SetLimits(maxIn, maxQ int) {
	if maxIn < 1 {
		maxIn = 1
	}
	if maxQ < 0 {
		maxQ = 0
	}
	g.mu.Lock()
	g.maxIn = maxIn
	g.maxQ = maxQ
	g.mu.Unlock()
}

// Depth is the number of requests waiting, not including the one running.
func (g *Gate) Depth() (queued, inflight int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.queued, g.inflight
}

// Acquire takes a slot or returns ErrFull. release must be called once.
func (g *Gate) Acquire(ctx context.Context) (func(), error) {
	g.mu.Lock()
	if g.inflight < g.maxIn {
		g.inflight++
		g.mu.Unlock()
		return g.release, nil
	}
	if g.queued >= g.maxQ {
		g.mu.Unlock()
		return nil, ErrFull
	}
	ch := make(chan struct{})
	g.queued++
	g.waiters = append(g.waiters, ch)
	g.mu.Unlock()

	select {
	case <-ctx.Done():
		g.abandon(ch)
		return nil, ctx.Err()
	case <-ch:
		return g.release, nil
	}
}

func (g *Gate) abandon(ch chan struct{}) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for i, w := range g.waiters {
		if w == ch {
			g.waiters = append(g.waiters[:i], g.waiters[i+1:]...)
			g.queued--
			return
		}
	}
	// The slot was already handed off. Give it to the next waiter or drop it.
	g.handoffLocked()
}

func (g *Gate) release() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.handoffLocked()
}

func (g *Gate) handoffLocked() {
	if len(g.waiters) > 0 {
		ch := g.waiters[0]
		g.waiters = g.waiters[1:]
		g.queued--
		// inflight stays the same: the waiter inherits the slot.
		close(ch)
		return
	}
	if g.inflight > 0 {
		g.inflight--
	}
}
