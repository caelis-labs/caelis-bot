package tasks

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"
	"testing/synctest"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/workerread"
)

func TestReadTaskRetriesFailedObservationWriteBeforeRestart(t *testing.T) {
	root := t.TempDir()
	owner := newRuntime()
	m := openFixture(t, root, "fixture", owner)
	task := start(t, m, "original-start")
	owner.complete(task.ID)
	settled := owner.states[task.ID]
	settled.Activity = "idle"
	owner.states[task.ID] = settled
	if err := m.RefreshWatchlist(); err != nil {
		t.Fatal(err)
	}
	reportID := m.state.Records[task.ID].ReportID
	pending, err := os.ReadFile(m.path)
	if err != nil || reportID == "" || m.state.Records[task.ID].ReportState != "pending" {
		t.Fatalf("original completion was not pending: %q, %v", reportID, err)
	}

	save := m.write
	m.write = func() error {
		if m.state.Records[task.ID].ReportState != "observed" {
			return save()
		}
		// Block atomic replacement at the acknowledgement write only. Prior
		// refresh checkpoints can see and preserve the real pending ledger.
		previous := m.path + ".previous"
		if err := os.Rename(m.path, previous); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(m.path, 0700); err != nil {
			t.Fatal(err)
		}
		err := save()
		if removeErr := os.Remove(m.path); removeErr != nil {
			t.Fatal(removeErr)
		}
		if restoreErr := os.Rename(previous, m.path); restoreErr != nil {
			t.Fatal(restoreErr)
		}
		return err
	}
	read, err := m.ReadTask(t.Context(), task.ID)
	var failure *localstate.WriteError
	if read.ID != task.ID || read.Status != "completed" || !errors.As(err, &failure) || failure.Stage != "rename" {
		t.Fatalf("completed read did not reach its ledger write: %+v, %v", read, err)
	}
	if durable, err := os.ReadFile(m.path); err != nil || !bytes.Equal(pending, durable) {
		t.Fatalf("failed replacement changed the pending ledger: %v", err)
	}

	writes := 0
	m.write = func() error {
		writes++
		return save()
	}
	for range 2 {
		if err := m.RefreshWatchlist(); err != nil {
			t.Fatal(err)
		}
	}
	reopened := openFixture(t, root, "fixture", owner)
	record := reopened.state.Records[task.ID]
	state := record.ReportState
	if err := reopened.DeliverTaskReport(t.Context()); err != nil {
		t.Fatal(err)
	}
	if record.ReportID != reportID || state != "observed" || owner.reports != 0 || writes != 1 {
		t.Fatalf("after restart: report=%q state=%q submitted=%d refresh writes=%d", record.ReportID, state, owner.reports, writes)
	}
}

// A replacement can finish after the previous owner has given up waiting.
// Reopening must wait for that path or fail closed, even if its old bytes
// describe an otherwise valid pending report.
func TestReopenWaitsForOriginalTaskLedger(t *testing.T) {
	root := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		owner := newRuntime()
		m := openFixture(t, root, "fixture", owner)
		task := start(t, m, "original-start")
		owner.complete(task.ID)
		if err := m.RefreshWatchlist(); err != nil {
			t.Fatal(err)
		}
		m.state.Records[task.ID].ReportState = "observed"
		entered, release := make(chan struct{}), make(chan struct{})
		done := make(chan error, 1)
		go func() {
			done <- localstate.Write(m.path, localstate.PrepareWrite(func() (any, error) {
				close(entered)
				<-release
				return m.state, nil
			}))
		}()
		<-entered
		type result struct {
			m   *Manager
			err error
		}
		reopened := make(chan result, 1)
		go func() {
			next, err := Open(m.path, m.root, "fixture", owner, owner, owner.Snapshot)
			reopened <- result{next, err}
		}()
		synctest.Wait()
		early := len(reopened) != 0
		close(release)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		got := <-reopened
		if got.err != nil {
			t.Fatal(got.err)
		}
		if err := got.m.DeliverTaskReport(t.Context()); err != nil {
			t.Fatal(err)
		}
		if early || owner.reports != 0 || owner.starts != 1 {
			t.Fatalf("reopened before replacement=%v starts=%d delayed notices=%d", early, owner.starts, owner.reports)
		}
	})
}

func TestChangedConversationReadableWithoutCheckpointProof(t *testing.T) {
	root := t.TempDir()
	owner := &sharedOutputFixture{fixtureRuntime: newRuntime(), messages: []api.TaskConversationMessage{{ID: "original", Role: "assistant", Text: "fixture"}}}
	m, err := Open(root+"/tasks.json", root+"/Tasks", "fixture", owner, owner, owner.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	id := start(t, m, "original-request").ID
	owner.complete(id)
	v := owner.states[id]
	v.Activity = "idle"
	owner.states[id] = v
	save := m.write
	writes := 0
	m.write = func() error { writes++; return &localstate.WriteError{Stage: "queue", Err: context.DeadlineExceeded} }
	read := &workerread.Scope{}
	c, err := m.ReadTaskConversation(workerread.WithScope(t.Context(), read), id)
	if err != nil || writes != 1 || len(c.Messages) != 1 || c.Status != "completed" || read.ResultFingerprint != "" || read.ConfirmReport != nil {
		t.Fatal("read failed or uncommitted observation became authoritative", err, writes, c.Status)
	}
	rows, err := m.QueryTaskHistory(api.TaskHistoryQuery{Query: id})
	if err != nil || len(rows) != 1 || rows[0].Status != "working" {
		t.Fatal("uncommitted status published")
	}
	m.write = save
	_, err = m.ReadTaskConversation(workerread.WithScope(t.Context(), read), id)
	if err != nil || read.ResultFingerprint == "" || read.ConfirmReport == nil || owner.starts != 1 {
		t.Fatal("recovery lost result or replayed work", err)
	}
}
