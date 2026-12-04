package knowledge

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// Refresher rebuilds the pack on a schedule and hands it on only when its
// content changed. It starts no goroutine of its own: Run blocks in the
// caller's and returns when the context ends.
type Refresher struct {
	src      Source
	every    time.Duration
	onChange func(Pack) error

	mu   sync.Mutex
	last Pack
}

// NewRefresher rebuilds from src every interval (an hour when every <= 0)
// and calls onChange with each pack whose Hash differs from the last one
// handed on successfully. A pack onChange fails to take is offered again on
// the next run, so a sink that was not ready yet (the agent not created) is
// filled once it is.
func NewRefresher(src Source, every time.Duration, onChange func(Pack) error) *Refresher {
	if every <= 0 {
		every = time.Hour
	}
	return &Refresher{src: src, every: every, onChange: onChange}
}

// Refresh builds once. It reports whether the pack changed; onChange has
// been called when it did. A failed build keeps the last pack.
func (r *Refresher) Refresh(ctx context.Context) (bool, error) {
	p, err := Build(ctx, r.src)
	if err != nil {
		return false, err
	}
	r.mu.Lock()
	changed := p.Hash != r.last.Hash
	r.mu.Unlock()
	if !changed {
		return false, nil
	}
	if r.onChange != nil {
		if err := r.onChange(p); err != nil {
			return false, err
		}
	}
	r.mu.Lock()
	r.last = p
	r.mu.Unlock()
	return true, nil
}

// Current is the last pack built, the zero Pack before the first.
func (r *Refresher) Current() Pack {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.last
}

// Run builds now, then every interval, until ctx is done.
func (r *Refresher) Run(ctx context.Context) {
	t := time.NewTicker(r.every)
	defer t.Stop()
	for {
		if _, err := r.Refresh(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("fbsales knowledge: rebuild failed; keeping the last pack", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
