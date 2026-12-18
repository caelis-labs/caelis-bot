package acp

import (
	"context"
	"errors"
	"io"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"

	wire "github.com/caelis-labs/acp-go-sdk"
)

// Hold a graceful shutdown between protocol EOF and the SDK waiter's return.
// Count a second process-tree signal independently of the final wait result.
type heldAgentProcess struct {
	release           chan struct{}
	shutdowns, forced atomic.Int32
	result            error
}

func (p *heldAgentProcess) Close() error {
	p.forced.Add(1)
	return syscall.EPERM
}

func (p *heldAgentProcess) Wait(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-p.release:
		return p.result
	}
}

func (p *heldAgentProcess) Shutdown(ctx context.Context) error {
	p.shutdowns.Add(1)
	return p.Wait(ctx)
}

func TestACPRetiredResidentShutdownOwnership(t *testing.T) {
	for _, tc := range []struct {
		name                           string
		engineFirst, completed, cancel bool
		result                         error
	}{
		{name: "engine first", engineFirst: true},
		{name: "retirement first"},
		{name: "cleanup error", result: syscall.EPERM},
		{name: "completed cleanup error", completed: true, result: syscall.EPERM},
		{name: "engine cancellation interrupts retirement", cancel: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := fixtureEngine(t, fixtureOptions(t, ""), false)
				proc := &heldAgentProcess{release: make(chan struct{}), result: tc.result}
				reader, writer := io.Pipe()
				defer writer.Close()
				rpc, err := wire.NewUnstartedConnection(nil, io.Discard, reader, wire.ConnectionOptions{})
				if err != nil {
					t.Fatal(err)
				}
				rpc.Start()
				active := &turn{done: make(chan struct{})}
				c := &connection{process: proc, rpc: rpc}
				old := &session{active: active, connection: c}
				e.past = []*session{old}
				go e.observeConnection(old, c, true)
				go e.closeRetiredWhenIdle(old)
				synctest.Wait()
				if proc.forced.Load() != 0 || proc.shutdowns.Load() != 0 || rpc.Err() != nil {
					t.Error("retired process was stopped during its active turn")
				}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				joined := make(chan error, 1)
				stop := func() {
					go func() { joined <- e.Close(ctx) }()
					synctest.Wait()
				}
				if tc.engineFirst {
					stop()
				}
				e.mu.Lock()
				old.active = nil
				close(active.done)
				e.mu.Unlock()
				synctest.Wait()
				if tc.completed {
					close(proc.release)
					synctest.Wait()
				}
				if !tc.engineFirst {
					stop()
				}
				if proc.shutdowns.Load() != 1 || proc.forced.Load() != 0 || rpc.Err() == nil {
					t.Errorf("want one graceful shutdown after RPC close, got shutdowns=%d forced=%d rpc=%v", proc.shutdowns.Load(), proc.forced.Load(), rpc.Err())
				}
				want := tc.result
				if !tc.completed {
					select {
					case err := <-joined:
						t.Errorf("Close returned before the process waiter: %v", err)
						close(proc.release)
						return
					default:
					}
					if tc.cancel {
						cancel()
						want = context.Canceled
					} else {
						close(proc.release)
					}
				}
				if err := <-joined; !errors.Is(err, want) {
					t.Errorf("Close = %v, want %v", err, want)
				}
			})
		})
	}
}
