package syncer

import (
	"context"
	"sync"
)

// pauser blocks workers while paused. Resume releases all waiters.
type pauser struct {
	mu     sync.Mutex
	paused bool
	ch     chan struct{}
}

func (p *pauser) Pause() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.paused {
		p.paused = true
		p.ch = make(chan struct{})
	}
}

func (p *pauser) Resume() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.paused {
		p.paused = false
		close(p.ch)
	}
}

func (p *pauser) IsPaused() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.paused
}

// wait returns once the pauser is not paused. It returns false if ctx ends first.
func (p *pauser) wait(ctx context.Context) bool {
	for {
		p.mu.Lock()
		if !p.paused {
			p.mu.Unlock()
			return ctx.Err() == nil
		}
		ch := p.ch
		p.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return false
		}
	}
}
