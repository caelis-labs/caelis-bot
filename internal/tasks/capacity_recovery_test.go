package tasks

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type retiringRuntime struct{ *fixtureRuntime }

type unreadableRuntime struct {
	*retiringRuntime
	unreadable map[string]bool
	selected   string
	owners     map[string]string
}

func newUnreadableRuntime() *unreadableRuntime {
	return &unreadableRuntime{retiringRuntime: &retiringRuntime{newRuntime()}, unreadable: map[string]bool{}, owners: map[string]string{}}
}

func (f *unreadableRuntime) ReadWork(_ context.Context, id string) (api.Task, error) {
	if f.unreadable[id] {
		return api.Task{}, errors.New("original owner unavailable")
	}
	s, ok := f.states[id]
	if !ok {
		return api.Task{}, errors.New("missing original owner")
	}
	return s.Task, nil
}
func (f *unreadableRuntime) SendWork(ctx context.Context, in api.TaskMessage) (api.Task, error) {
	s := f.states[in.ID]
	if s.Task.Status == "unknown" || s.Task.Status == "unavailable" {
		return s.Task, errors.New("original receipt unresolved or retired")
	}
	return f.fixtureRuntime.SendWork(ctx, in)
}

func (f *unreadableRuntime) BindWork(_ context.Context, _ api.TaskStart, id, original string) (string, error) {
	if original != "" {
		return original, nil
	}
	f.owners[id] = f.selected
	return f.selected, nil
}
func (f *unreadableRuntime) OwnsWork(runtime string) bool {
	return runtime == "codex" || runtime == "caelis"
}
func (f *unreadableRuntime) WorkStates() []api.WorkState {
	states := f.fixtureRuntime.WorkStates()
	for i := range states {
		states[i].Runtime = f.owners[states[i].Task.ID]
	}
	return states
}

func TestRunningCountSeparatesHistoryUnknownAndWatchlist(t *testing.T) {
	for _, provider := range []string{"codex", "caelis"} {
		t.Run(provider, func(t *testing.T) {
			f := &retiringRuntime{newRuntime()}
			root := t.TempDir()
			m, err := Open(root+"/tasks.json", root+"/Tasks", provider, f, f, f.Snapshot)
			if err != nil {
				t.Fatal(err)
			}
			first := start(t, m, "capacity-first")
			second := start(t, m, "capacity-second")
			if _, err := m.PinTask(first.ID, false); err != nil {
				t.Fatal(err)
			}
			if page, err := m.QueryTasks(api.TaskQuery{}); err != nil || page.Running != 2 {
				t.Fatal("unpin changed work concurrency", page, err)
			}
			s := f.states[first.ID]
			s.Task.Status = "completed"
			f.states[first.ID] = s
			s = f.states[second.ID]
			s.Task.Status, s.Activity = "unknown", "active"
			f.states[second.ID] = s
			if err := m.RefreshWatchlist(); err != nil {
				t.Fatal(err)
			}
			if page, err := m.QueryTasks(api.TaskQuery{}); err != nil || page.Running != 1 {
				t.Fatal("terminal or active unknown count wrong", page, err)
			}
			start(t, m, "capacity-third")
			s = f.states[second.ID]
			s.Activity = ""
			f.states[second.ID] = s

			s.Activity = "idle"
			f.states[second.ID] = s
			if v, err := m.ReadTask(t.Context(), second.ID); err != nil || v.Status != "unknown" {
				t.Fatal(v, err)
			}
			if _, err := m.SendTask(t.Context(), api.TaskMessage{ID: second.ID, RequestID: "new-after-retire", Prompt: "resume"}); err == nil {
				t.Fatal("retired task resumed")
			}
			if v, err := m.ReadTask(t.Context(), second.ID); err != nil || v.Status != "unknown" {
				t.Fatal("retired history lost", v, err)
			}
			if page, err := m.QueryTasks(api.TaskQuery{}); err != nil || page.Running != 1 {
				t.Fatal("idle original still counted as active", page, err)
			}
			start(t, m, "capacity-fourth")
			m, err = Open(root+"/tasks.json", root+"/Tasks", provider, f, f, f.Snapshot)
			if err != nil {
				t.Fatal(err)
			}
			if v, err := m.ReadTask(t.Context(), second.ID); err != nil || v.Status != "unknown" {
				t.Fatal("retired task revived after restart", v, err)
			}
		})
	}
}

func TestParallelStartAdmissionKeepsEachRequestIndependent(t *testing.T) {
	f := newRuntime()
	m := openFixture(t, t.TempDir(), "codex", f)
	var wg sync.WaitGroup
	results := make(chan error, 12)
	for i := range 12 {
		wg.Go(func() { _, err := m.StartTask(t.Context(), input(fmt.Sprintf("parallel-%02d", i))); results <- err })
	}
	wg.Wait()
	close(results)
	accepted := 0
	for err := range results {
		if err == nil {
			accepted++
		}
	}
	if accepted != 12 || f.starts != 12 {
		t.Fatal("admission raced", accepted, f.starts)
	}
}

func TestDuplicateStartSnapshotsRecordWhileObservationCanProceed(t *testing.T) {
	f := newRuntime()
	m := openFixture(t, t.TempDir(), "codex", f)
	original := start(t, m, "same-observed-request")
	m.op.Lock() // Serialize dispatch, but never serialize independent observation.
	duplicate := make(chan api.Task, 1)
	duplicateErr := make(chan error, 1)
	go func() {
		v, err := m.StartTask(context.Background(), input("same-observed-request"))
		duplicate <- v
		duplicateErr <- err
	}()
	observed := make(chan error, 1)
	go func() { observed <- m.RefreshWatchlist() }()
	select {
	case err := <-observed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		m.op.Unlock()
		t.Fatal("observation waited for duplicate dispatch lock")
	}
	m.op.Unlock()
	select {
	case v := <-duplicate:
		if err := <-duplicateErr; err != nil || v.ID != original.ID || f.starts != 1 {
			t.Fatal("duplicate did not retain original record", v, err, f.starts)
		}
	case <-time.After(time.Second):
		t.Fatal("duplicate did not settle after observation")
	}
}

func TestOneUnreadableUnknownDoesNotBlockOtherRuntime(t *testing.T) {
	f := newUnreadableRuntime()
	f.selected = "codex"
	root := t.TempDir()
	m, err := Open(root+"/tasks.json", root+"/Tasks", "codex", f, f, f.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	old := start(t, m, "original-unknown")
	s := f.states[old.ID]
	s.Task.Status, s.Task.Outcome, s.Activity = "unknown", "rejected", ""
	f.states[old.ID] = s
	f.unreadable[old.ID] = true
	m, err = Open(root+"/tasks.json", root+"/Tasks", "codex", f, f, f.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	f.selected = "caelis"
	if page, err := m.QueryTasks(api.TaskQuery{}); err != nil || page.Running != 0 || page.Reserved != 1 {
		t.Fatal("unconfirmed activity was not shown separately", page, err)
	}
	for i := range 7 {
		v := start(t, m, fmt.Sprintf("healthy-caelis-%d", i))
		if f.owners[v.ID] != "caelis" {
			t.Fatal("healthy task routed away from Caelis", v, f.owners[v.ID])
		}
	}
	if f.starts != 8 || f.owners[old.ID] != "codex" {
		t.Fatal("unreadable Codex owner blocked independent Caelis starts", f.starts, f.owners)
	}
	if page, err := m.QueryTasks(api.TaskQuery{}); err != nil || page.Running != 7 || page.Reserved != 1 {
		t.Fatal("active and unconfirmed work were miscounted", page, err)
	}
	if _, err := m.ReadTask(t.Context(), old.ID); err == nil {
		t.Fatal("unreadable original was retired")
	}
	if _, err := m.SendTask(t.Context(), api.TaskMessage{ID: old.ID, RequestID: "new-continuation", Prompt: "resume"}); err == nil {
		t.Fatal("unknown original was continued")
	}
	f.unreadable[old.ID] = false
	s = f.states[old.ID]
	s.Activity = "idle" // Only a positive original-owner read may release it.
	f.states[old.ID] = s
	if _, err := m.ReadTask(t.Context(), old.ID); err != nil {
		t.Fatal(err)
	}
	start(t, m, "ninth-potential-worker")
	if page, err := m.QueryTasks(api.TaskQuery{}); err != nil || page.Running != 8 || page.Reserved != 0 {
		t.Fatal("confirmed idle original still counted as unconfirmed", page, err)
	}
	m, err = Open(root+"/tasks.json", root+"/Tasks", "codex", f, f, f.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if task, err := m.ReadTask(t.Context(), old.ID); err != nil || task.Status != "unknown" || task.Outcome != "rejected" {
		t.Fatal("retired original was lost on restart", task, err)
	}
}

func TestMultipleUnreadableUnknownsRemainVisible(t *testing.T) {
	f := newUnreadableRuntime()
	f.selected = "codex"
	m, err := Open(t.TempDir()+"/tasks.json", t.TempDir()+"/Tasks", "codex", f, f, f.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for i := range 8 {
		v := start(t, m, fmt.Sprintf("old-unknown-%d", i))
		ids = append(ids, v.ID)
	}
	for _, id := range ids {
		s := f.states[id]
		s.Task.Status, s.Activity = "unknown", ""
		f.states[id] = s
		f.unreadable[id] = true
	}
	if page, err := m.QueryTasks(api.TaskQuery{}); err != nil || page.Running != 0 || page.Reserved != 8 {
		t.Fatal("unknown reservation count wrong", page, err)
	}
	delete(f.unreadable, ids[0])
	s := f.states[ids[0]]
	s.Activity = "idle"
	f.states[ids[0]] = s
	if _, err := m.ReadTask(t.Context(), ids[0]); err != nil {
		t.Fatal(err)
	}
	start(t, m, "beyond-eight")
	if page, err := m.QueryTasks(api.TaskQuery{}); err != nil || page.Running != 1 || page.Reserved != 7 {
		t.Fatal("one confirmed idle owner changed unrelated counts", page, err)
	}
}

func TestUnreadableUnknownDoesNotBlockIndependentTerminalRestart(t *testing.T) {
	f := newUnreadableRuntime()
	f.selected = "codex"
	m, err := Open(t.TempDir()+"/tasks.json", t.TempDir()+"/Tasks", "codex", f, f, f.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	old := start(t, m, "unknown-original")
	s := f.states[old.ID]
	s.Task.Status, s.Activity = "unknown", ""
	f.states[old.ID] = s
	f.unreadable[old.ID] = true
	other := start(t, m, "healthy-original")
	f.complete(other.ID)
	continued, err := m.SendTask(t.Context(), api.TaskMessage{ID: other.ID, RequestID: "healthy-continuation", Prompt: "continue the completed task"})
	if err != nil || continued.Status != "working" || f.states[old.ID].Task.Status != "unknown" {
		t.Fatal("unreadable unrelated original blocked a healthy continuation", continued, err)
	}
}

func TestParallelAdmissionWithUncertainOriginal(t *testing.T) {
	f := newUnreadableRuntime()
	f.selected = "codex"
	m, err := Open(t.TempDir()+"/tasks.json", t.TempDir()+"/Tasks", "codex", f, f, f.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	old := start(t, m, "old-unreadable")
	s := f.states[old.ID]
	s.Task.Status, s.Activity = "unknown", ""
	f.states[old.ID] = s
	f.unreadable[old.ID] = true
	var wg sync.WaitGroup
	results := make(chan error, 20)
	for i := range 20 {
		wg.Go(func() {
			_, err := m.StartTask(t.Context(), input(fmt.Sprintf("parallel-with-unknown-%02d", i)))
			results <- err
		})
	}
	wg.Wait()
	close(results)
	accepted := 0
	for err := range results {
		if err == nil {
			accepted++
		}
	}
	if accepted != 20 || f.starts != 21 {
		t.Fatal("uncertain original prevented independent starts", accepted, f.starts)
	}
}
