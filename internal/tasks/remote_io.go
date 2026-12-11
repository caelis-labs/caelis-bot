package tasks

import (
	"context"
	"sync"

	"github.com/caelis-labs/caelis-bot/internal/lockwait"
)

func (m *Manager) taskEnvironment(id string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.state.Records[id]; r != nil {
		return r.View.Machine
	}
	return ""
}

// The same Manager serializes each target's admissions, without holding its
// local ledger fence across peer I/O. No task/receipt authority lives in this map.
type environmentOperation struct {
	mu     sync.Mutex
	users  int
	starts map[string]int
}

func (m *Manager) environmentOperation(ctx context.Context, machine string) (func(), error) {
	release, _, err := m.waitEnvironment(ctx, machine, "")
	return release, err
}

func (m *Manager) waitEnvironment(ctx context.Context, machine, startID string) (release func(), sameStart bool, err error) {
	if machine == "" {
		return func() {}, false, nil
	}
	m.environmentMu.Lock()
	if m.environmentOps == nil {
		m.environmentOps = map[string]*environmentOperation{}
	}
	gate := m.environmentOps[machine]
	if gate == nil {
		gate = &environmentOperation{}
		m.environmentOps[machine] = gate
	}
	gate.users++
	if startID != "" {
		if gate.starts == nil {
			gate.starts = make(map[string]int)
		}
		gate.starts[startID]++
	}
	m.environmentMu.Unlock()
	drop := func() bool {
		m.environmentMu.Lock()
		defer m.environmentMu.Unlock()
		if startID != "" {
			gate.starts[startID]--
			if gate.starts[startID] == 0 {
				delete(gate.starts, startID)
			}
		}
		gate.users--
		if gate.users == 0 {
			delete(m.environmentOps, machine)
		}
		return gate.starts[startID] != 0
	}
	if e := lockwait.Lock(ctx, &gate.mu); e != nil {
		return nil, drop(), e
	}
	return func() { gate.mu.Unlock(); drop() }, false, nil
}

// Caller owns op and an environment admission lock. Ledger mutations stay under
// op; native I/O retains its original task/op/owner and can complete independently.
func workerIO[T any](m *Manager, machine string, call func() (T, error)) (T, error) {
	if machine == "" {
		return call()
	}
	m.op.Unlock()
	defer m.op.Lock()
	return call()
}
func workerAction(m *Manager, machine string, call func() error) error {
	_, e := workerIO(m, machine, func() (struct{}, error) { return struct{}{}, call() })
	return e
}
