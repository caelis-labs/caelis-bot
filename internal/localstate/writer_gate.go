package localstate

import (
	"context"
	"sync"
)

// A document has one gate while a writer, a readback or any waiter needs
// it. Content-addressed files can have a different path on every write.
type documentGate struct {
	path string
	slot chan struct{}
	refs int // includes waiters, protected by writersMu
}

var (
	writersMu sync.Mutex
	writers   = make(map[string]*documentGate)
)

func acquireWriter(ctx context.Context, path string) (*documentGate, error) {
	writersMu.Lock()
	gate := writers[path]
	if gate == nil {
		gate = &documentGate{path: path, slot: make(chan struct{}, 1)}
		writers[path] = gate
	}
	gate.refs++
	writersMu.Unlock()

	select {
	case gate.slot <- struct{}{}:
		return gate, nil
	case <-ctx.Done():
		gate.unref()
		return nil, ctx.Err()
	}
}

func (g *documentGate) release() {
	<-g.slot
	g.unref()
}

// Retire under the same lock used to join. A new caller must never get
// a second gate while another caller can still acquire the first one.
func (g *documentGate) unref() {
	writersMu.Lock()
	g.refs--
	if g.refs == 0 {
		delete(writers, g.path)
	}
	writersMu.Unlock()
}
