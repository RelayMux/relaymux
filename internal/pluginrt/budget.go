package pluginrt

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/plugins"
	"github.com/dop251/goja"
)

const maxSubmitTimeoutSec = 240
const defaultIOTimeout = 25 * time.Second

// Installed or pinned image adapters may predate their built-in budget field.
// Only inherit an opted-in built-in limit; custom adapters keep their defaults.
func legacyImageSubmitBudget(pluginID string, m Manifest) int {
	if m.Async || m.Modality != domain.ModalityImage || pluginID != m.ID {
		return 0
	}
	data, err := plugins.FS.ReadFile(pluginID + "/manifest.json")
	var builtin Manifest
	if err != nil || json.Unmarshal(data, &builtin) != nil || builtin.ID != m.ID ||
		builtin.Modality != m.Modality || builtin.SubmitTimeoutSec <= 0 {
		return 0
	}
	return min(builtin.SubmitTimeoutSec, m.TimeoutSec, maxSubmitTimeoutSec)
}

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
