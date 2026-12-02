package web

import (
	"context"
	"fmt"
	"sync"
)

// flightGroup runs one computation per key at a time. The first caller of a
// key starts the work on its own goroutine, detached from that caller's
// context; every caller of the key, the first included, waits for it and may
// stop waiting when its own context ends, which never cancels the work.
type flightGroup struct {
	mu sync.Mutex
	m  map[string]*flightCall
}

type flightCall struct {
	done chan struct{}
	val  *processed
	err  error
}

// do returns the result of fn for key; shared reports that another caller
// started the work.
func (g *flightGroup) do(ctx context.Context, key string, fn func(context.Context) (*processed, error)) (v *processed, shared bool, err error) {
	g.mu.Lock()
	if g.m == nil {
		g.m = map[string]*flightCall{}
	}
	c, ok := g.m[key]
	if !ok {
		c = &flightCall{done: make(chan struct{})}
		g.m[key] = c
		work := context.WithoutCancel(ctx)
		go func() {
			defer func() {
				if p := recover(); p != nil {
					c.val, c.err = nil, fmt.Errorf("web: processing panicked: %v", p)
				}
				g.mu.Lock()
				delete(g.m, key)
				g.mu.Unlock()
				close(c.done)
			}()
			c.val, c.err = fn(work)
		}()
	}
	g.mu.Unlock()
	select {
	case <-c.done:
		return c.val, ok, c.err
	case <-ctx.Done():
		return nil, ok, ctx.Err()
	}
}
