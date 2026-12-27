package v2

import (
	"context"
	"sync"
)

// A shared decode or probe belongs to all current callers. Cancel it when the
// final caller leaves, and let a later request start fresh immediately.
type mediaFlights[T any] struct {
	mu    sync.Mutex
	calls map[string]*mediaCall[T]
}

type mediaCall[T any] struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiters int
	value   T
	err     error
}

func (g *mediaFlights[T]) do(ctx context.Context, key string, run func(context.Context) (T, error)) (T, error) {
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	g.mu.Lock()
	if g.calls == nil {
		g.calls = make(map[string]*mediaCall[T])
	}
	call := g.calls[key]
	if call == nil {
		shared, cancel := context.WithCancel(context.WithoutCancel(ctx))
		call = &mediaCall[T]{done: make(chan struct{}), cancel: cancel}
		g.calls[key] = call
		go func() {
			defer cancel()
			call.value, call.err = run(shared)
			g.mu.Lock()
			if g.calls[key] == call {
				delete(g.calls, key)
			}
			close(call.done)
			g.mu.Unlock()
		}()
	}
	call.waiters++
	g.mu.Unlock()
	select {
	case <-call.done:
		return call.value, call.err
	case <-ctx.Done():
		g.mu.Lock()
		call.waiters--
		if call.waiters == 0 && g.calls[key] == call {
			delete(g.calls, key)
			call.cancel()
		}
		g.mu.Unlock()
		return zero, ctx.Err()
	}
}
