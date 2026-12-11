package tasks

import (
	"bytes"
	"errors"
	"os"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/localstate"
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
