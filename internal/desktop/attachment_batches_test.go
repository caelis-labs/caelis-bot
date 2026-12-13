package desktop

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// Hold the first native read and the following queue slot until the user
// has picked the same path again. The backend owns all preparation and cleanup.
type draftBatchRuntime struct {
	api.Engine
	dispatching, queued, resume, settled chan struct{}
	submitted                            []string
}

func (e *draftBatchRuntime) Snapshot() api.Snapshot {
	return api.Snapshot{ChatOwner: "resident", CurrentTurn: "turn", CanSteer: true}
}

func (e *draftBatchRuntime) ReserveSteer(ctx context.Context, in api.Submission) (context.Context, api.SteerReservation, api.Receipt) {
	return ctx, draftBatchSlot{e, in.ID}, api.Receipt{}
}

type draftBatchSlot struct {
	engine *draftBatchRuntime
	id     string
}

func (slot draftBatchSlot) ChatOwner() string { return "resident" }
func (slot draftBatchSlot) TurnKey() string   { return "turn" }
func (slot draftBatchSlot) ReceivedAt() int64 { return 1 }
func (slot draftBatchSlot) DeferRecovery()    {}
func (slot draftBatchSlot) Wait(ctx context.Context) (context.Context, api.Receipt) {
	if slot.id == "second" {
		close(slot.engine.queued)
		<-slot.engine.settled
	}
	return ctx, api.Receipt{}
}
func (slot draftBatchSlot) Release() {
	if slot.id == "first" {
		close(slot.engine.settled)
	}
}

func (e *draftBatchRuntime) Submit(_ context.Context, in api.Submission, files []api.InputFile) (api.Receipt, error) {
	if in.ID == "first" {
		close(e.dispatching)
		<-e.resume
	}
	if len(files) != 1 {
		return api.Receipt{}, fmt.Errorf("expected one file, got %d", len(files))
	}
	data, err := os.ReadFile(files[0].Path)
	if err != nil {
		return api.Receipt{}, err
	}
	e.submitted = append(e.submitted, in.ID+"="+string(data))
	return api.Receipt{ID: in.ID, Outcome: "accepted", ChatOwner: "resident"}, nil
}

func TestDraftFileReselectionDuringDispatchAndQueue(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "same.png")
	selection := filepath.Join(root, "draft-files.json")
	s, _, _ := setup()
	if err := s.configureSelection(selection); err != nil {
		t.Fatal(err)
	}
	engine := &draftBatchRuntime{
		dispatching: make(chan struct{}), queued: make(chan struct{}),
		resume: make(chan struct{}), settled: make(chan struct{}),
	}
	back := backend.NewService(engine, s.resolveDraftFiles, s.consumeDraftFilesChecked, nil, nil)
	backend.ConfigureWorkerInputs(back, filepath.Join(root, "inputs"))
	if err := back.ConfigureDraft(filepath.Join(root, "draft.json")); err != nil {
		t.Fatal(err)
	}
	s.reservedDraftFileIDs = func() []string { return backend.ReservedDraftFileIDs(back) }
	s.pickFiles = func() ([]string, error) { return []string{path, path}, nil }
	s.readClipboard = func() ([]string, []byte, error) { return []string{path, path}, nil, nil }
	var selected []DraftFile
	var images [][]byte
	pick := func(width int) string {
		t.Helper()
		writeLocalChatTestPNG(t, path, width)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		images = append(images, data)
		files, err := s.PickFiles()
		i := len(selected)
		if err != nil || len(files) != i+1 || !slices.Equal(files[:i], selected) {
			t.Fatal("reselection lost or changed an earlier batch", files, err)
		}
		id := files[i].ID
		if id == "" || !files[i].Image || slices.ContainsFunc(selected, func(f DraftFile) bool { return f.ID == id }) {
			t.Fatal("reselection did not get an independent ID", files)
		}
		selected = files
		pasted, err := s.PasteAttachments()
		if err != nil || !slices.Equal(pasted.Files, selected) {
			t.Fatal("same editable selection was duplicated", pasted.Files, err)
		}
		return id
	}
	var callers sync.WaitGroup
	defer callers.Wait()
	resume := sync.OnceFunc(func() { close(engine.resume) })
	defer resume()
	done := make(chan api.Receipt, 2)
	submit := func(id, fileID string, reached <-chan struct{}) {
		t.Helper()
		input := api.Submission{ID: id, Text: "same", FileIDs: []string{fileID}}
		callers.Go(func() {
			receipt, err := back.Submit(t.Context(), input)
			if err != nil {
				t.Error(err)
			}
			done <- receipt
		})
		select {
		case <-reached:
		case receipt := <-done:
			t.Fatal("submission settled before release", receipt)
		case <-time.After(5 * time.Second):
			t.Fatal("submission did not reach its expected stage", input.ID)
		}
	}
	submit("first", pick(16), engine.dispatching)
	submit("second", pick(24), engine.queued)
	pick(32)
	resume()
	for range 2 {
		if receipt := <-done; receipt.Outcome != "accepted" {
			t.Fatal("submission failed", receipt)
		}
	}
	if !slices.Equal(engine.submitted, []string{"first=" + string(images[0]), "second=" + string(images[1])}) {
		t.Fatal("dispatch read changed image bytes")
	}
	restored, _, _ := setup()
	if err := restored.configureSelection(selection); err != nil {
		t.Fatal(err)
	}
	if remaining := restored.DraftFiles(); !slices.Equal(remaining, selected[2:]) {
		t.Fatal("acceptance consumed a later selection or restored sent IDs", remaining)
	}
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, images[2]) {
		t.Fatal("cleanup changed the user's file", err)
	}
}

func TestReservedOwnedFileSurvivesUntilLastSelectionIsRemoved(t *testing.T) {
	s, _, _ := setup()
	selection := filepath.Join(t.TempDir(), "draft-files.json")
	if err := s.configureSelection(selection); err != nil {
		t.Fatal(err)
	}
	s.readClipboard = func() ([]string, []byte, error) { return nil, pastePNG(t), nil }
	pasted, err := s.PasteAttachments()
	if err != nil || len(pasted.Files) != 1 {
		t.Fatal("image paste failed", err)
	}
	path := s.files[0].path
	reserved := []string{pasted.Files[0].ID}
	s.reservedDraftFileIDs = func() []string { return reserved }
	s.pickFiles = func() ([]string, error) { return []string{path}, nil }
	files, err := s.PickFiles()
	if err != nil || len(files) != 2 || files[1].ID == reserved[0] {
		t.Fatal("reselection did not get a new ID", files, err)
	}
	if err := s.consumeDraftFilesChecked(reserved); err != nil {
		t.Fatal(err)
	}
	restored, _, _ := setup()
	if err := restored.configureSelection(selection); err != nil {
		t.Fatal(err)
	}
	if _, err := restored.DraftImagePreview(files[1].ID); err != nil {
		t.Fatal("original cleanup removed the newer selection's bytes", err)
	}
	if _, err := restored.RemoveFile(files[1].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("last removal did not clean the private file", err)
	}
}
