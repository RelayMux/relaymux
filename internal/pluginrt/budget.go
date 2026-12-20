package pluginrt

import (
	"context"
	"sync"
	"time"

	"github.com/dop251/goja"
)

const maxSubmitTimeoutSec = 240
const defaultIOTimeout = 25 * time.Second

// hookBudget counts cumulative VM wall time between trusted host I/O calls.
// Generations prevent a timer racing with pause from interrupting a later segment.
type hookBudget struct {
	mu        sync.Mutex
	vm        *goja.Runtime
	remaining time.Duration
	timer     *time.Timer
	started   time.Time
	epoch     uint64
}

func (b *hookBudget) resume() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.remaining <= 0 {
		b.vm.Interrupt("plugin hook cpu timeout exceeded")
		return
	}
	b.epoch++
	epoch := b.epoch
	b.started = time.Now()
	b.timer = time.AfterFunc(b.remaining, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.epoch == epoch {
			b.vm.Interrupt("plugin hook cpu timeout exceeded")
		}
	})
}

func (b *hookBudget) pause() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.epoch++
	if b.timer != nil {
		b.timer.Stop()
		b.timer = nil
		b.remaining -= time.Since(b.started)
	}
	return b.remaining > 0
}

func (b *hookBudget) hostIO(ctx context.Context, timeoutMs int) (context.Context, func()) {
	if !b.pause() {
		b.vm.Interrupt("plugin hook cpu timeout exceeded")
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		return cancelled, func() {}
	}
	if timeoutMs <= 0 {
		return ctx, b.resume
	}
	ioCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutMs)*time.Millisecond)
	return ioCtx, func() { cancel(); b.resume() }
}
