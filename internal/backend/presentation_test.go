package backend

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

type draftEngine struct {
	snapshotEngine
	outcome string
}

func (e draftEngine) Submit(_ context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
	return api.Receipt{ID: in.ID, Outcome: e.outcome}, nil
}
func TestDurableDraftRestoresAndOnlyAcceptedSubmissionClears(t *testing.T) {
	for _, outcome := range []string{"accepted", "rejected", "unknown"} {
		t.Run(outcome, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "draft.json")
			create := func() *Service {
				s := NewService(draftEngine{outcome: outcome}, func([]string) ([]api.InputFile, error) { return nil, nil }, func([]string) error { return nil }, nil, nil)
				if err := s.ConfigureDraft(path); err != nil {
					t.Fatal(err)
				}
				return s
			}
			s := create()
			if _, err := s.SaveDraft(api.Draft{Text: "中文草稿\n第二行", ReferenceIDs: []string{"stable-reference"}}); err != nil {
				t.Fatal(err)
			}
			restored := create()
			d := restored.Draft()
			if d.Text != "中文草稿\n第二行" || len(d.ReferenceIDs) != 1 || d.Revision != 1 {
				t.Fatal("draft not restored")
			}
			info, err := os.Stat(path)
			if err != nil || !localstate.HasPrivateMode(path, info, 0600) {
				t.Fatal("draft not private", err)
			}
			if _, err := restored.Submit(context.Background(), api.Submission{ID: "attempt", Text: d.Text, ReferenceIDs: d.ReferenceIDs}); err != nil {
				t.Fatal(err)
			}
			next := create().Draft()
			if (next.Text == "") != (outcome == "accepted") {
				t.Fatal("draft cleared without acceptance or resurrected", outcome)
			}
		})
	}
}

func TestQuoteChangeKeepsNewDraftAfterOldSubmissionClears(t *testing.T) {
	s := NewService(snapshotEngine{}, nil, nil, nil, nil)
	if err := s.ConfigureDraft(filepath.Join(t.TempDir(), "draft.json")); err != nil {
		t.Fatal(err)
	}
	first, err := s.SaveDraft(api.Draft{Text: "同一正文", Quoted: &api.QuotedMessage{Text: "旧引用"}})
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.SaveDraft(api.Draft{Revision: first.Revision, Text: "同一正文", Quoted: &api.QuotedMessage{Text: "新引用"}})
	if err != nil {
		t.Fatal(err)
	}
	s.clearDraftAtRevision(api.Submission{Text: first.Text, Quoted: first.Quoted}, second.Revision)
	if got := s.Draft(); got.Quoted == nil || got.Quoted.Text != "新引用" {
		t.Fatalf("new quoted draft cleared by old submission: %+v", got)
	}
}

func TestDraftWriteCrossesOnlyItsSubmissionClear(t *testing.T) {
	for _, tc := range []struct {
		name       string
		hint       string
		settlement string
		editBefore bool
		editAfter  bool
		reopen     bool
		allow      bool
	}{
		{name: "exact clear", hint: "original", settlement: "accepted", allow: true},
		{name: "wrong receipt", hint: "other", settlement: "accepted"},
		{name: "missing receipt", settlement: "accepted"},
		{name: "new edit before settlement", hint: "original", settlement: "accepted", editBefore: true},
		{name: "new edit after settlement", hint: "original", settlement: "accepted", editAfter: true},
		{name: "unknown and intervening edit", hint: "original", settlement: "unknown", editBefore: true},
		{name: "reloaded binding", hint: "original", settlement: "accepted", reopen: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "draft.json")
			s := NewService(snapshotEngine{}, nil, nil, nil, nil)
			if err := s.ConfigureDraft(path); err != nil {
				t.Fatal(err)
			}
			first, err := s.SaveDraft(api.Draft{Text: "first turn"})
			if err != nil {
				t.Fatal(err)
			}
			original := api.Submission{ID: "original", Text: first.Text}
			if err := s.reserveDraftSend(t.Context(), original, first.Revision); err != nil {
				t.Fatal(err)
			}
			saveOtherEdit := func(revision uint64) {
				t.Helper()
				if _, err := s.SaveDraft(api.Draft{Revision: revision, Text: "other editor"}); err != nil {
					t.Fatal(err)
				}
			}
			if tc.editBefore {
				saveOtherEdit(first.Revision)
			}
			s.finishDraftDispatch(api.Receipt{ID: original.ID, Outcome: tc.settlement})
			if tc.editAfter {
				saveOtherEdit(first.Revision + 1)
			}
			if tc.reopen {
				if err := s.ConfigureDraft(path); err != nil {
					t.Fatal(err)
				}
			}
			before, _, err := readBindingDraft(path)
			if err != nil {
				t.Fatal(err)
			}
			delayed := api.Draft{Revision: first.Revision, AfterSubmissionID: tc.hint, Text: first.Text,
				ReferenceIDs: []string{"new-reference"}, Quoted: &api.QuotedMessage{Text: "new quote"}}
			saved, err := s.SaveDraft(delayed)
			if (err == nil) != tc.allow {
				t.Fatalf("unexpected save result: %+v %v", saved, err)
			}
			if tc.allow {
				if saved.Revision != before.Revision+1 || saved.AfterSubmissionID != "" {
					t.Fatalf("saved from the wrong base revision: %+v", saved)
				}
				if _, err := s.SaveDraft(delayed); err == nil {
					t.Fatal("a repeated stale save crossed a real edit")
				}
			}
			onDisk, _, err := readBindingDraft(path)
			if err != nil {
				t.Fatal(err)
			}
			if tc.allow {
				if onDisk.Revision != saved.Revision || onDisk.Text != delayed.Text || onDisk.Quoted == nil ||
					onDisk.Quoted.Text != delayed.Quoted.Text || len(onDisk.ReferenceIDs) != 1 || onDisk.ReferenceIDs[0] != delayed.ReferenceIDs[0] {
					t.Fatalf("next edit was not durable: %+v", onDisk)
				}
			} else if onDisk.Revision != before.Revision || onDisk.Text != before.Text {
				t.Fatalf("refused write displaced the current draft: %+v", onDisk)
			}
		})
	}
}

func TestCorruptDraftAndWriteFailureDoNotReplaceStoredContents(t *testing.T) {
	path := filepath.Join(t.TempDir(), "draft.json")
	if err := os.WriteFile(path, []byte("incomplete"), 0600); err != nil {
		t.Fatal(err)
	}
	s := NewService(snapshotEngine{}, nil, nil, nil, nil)
	if s.ConfigureDraft(path) == nil || s.Draft().Notice == "" {
		t.Fatal("corrupt draft hidden")
	}
	if _, err := s.SaveDraft(api.Draft{Text: "replacement"}); err == nil {
		t.Fatal("corrupt draft overwritten")
	}
	b, _ := os.ReadFile(path)
	if string(b) != "incomplete" {
		t.Fatal("changed corrupt file")
	}
	s = NewService(snapshotEngine{}, nil, nil, nil, nil)
	s.draftFile = t.TempDir() // Atomic rename cannot replace a directory.
	if _, err := s.SaveDraft(api.Draft{Text: "not persisted"}); err == nil || s.Draft().Text != "" {
		t.Fatal("reported unsaved draft as saved")
	}
}
func TestMessageLinksOnlyOpenExplicitWebURLs(t *testing.T) {
	opened := 0
	s := NewService(snapshotEngine{}, nil, nil, func(string) error { opened++; return nil }, nil)
	for _, url := range []string{"javascript:alert(1)", "file:///tmp/private", "data:text/html,test", "//example.com", "https://user:secret@example.com"} {
		if s.OpenMessageLink(url) == nil {
			t.Fatal("unsafe link accepted", url)
		}
	}
	if opened != 0 || s.OpenMessageLink("https://example.com/path?q=test") != nil || opened != 1 {
		t.Fatal("explicit web link failed")
	}
}

func TestDraftReferencePositionsPersistWithoutChangingSubmission(t *testing.T) {
	path := filepath.Join(t.TempDir(), "draft.json")
	create := func() *Service {
		s := NewService(draftEngine{outcome: "unknown"}, nil, nil, nil, nil)
		if err := s.ConfigureDraft(path); err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := create()
	positions := []api.DraftReferencePosition{{ID: "stable-reference", Offset: 2}}
	first, err := s.SaveDraft(api.Draft{Text: "中文 before after", ReferenceIDs: []string{"stable-reference"}, ReferencePositions: positions})
	if err != nil {
		t.Fatal(err)
	}
	positions[0].Offset = 0
	got := create().Draft()
	if len(got.ReferencePositions) != 1 || got.ReferencePositions[0].Offset != 2 {
		t.Fatalf("lost reference placement: %+v", got)
	}
	got.ReferencePositions[0].Offset = 1
	if s.Draft().ReferencePositions[0].Offset != 2 {
		t.Fatal("caller can mutate stored positions")
	}
	// Layout-only edits use the same CAS and cannot be cleared by an old send.
	next, err := s.SaveDraft(api.Draft{Revision: first.Revision, Text: first.Text, ReferenceIDs: first.ReferenceIDs, ReferencePositions: []api.DraftReferencePosition{{ID: "stable-reference", Offset: 3}}})
	if err != nil {
		t.Fatal(err)
	}
	s.clearDraftAtRevision(api.Submission{Text: first.Text, ReferenceIDs: first.ReferenceIDs}, first.Revision)
	if s.Draft().Revision != next.Revision || s.Draft().Text == "" {
		t.Fatal("old submission cleared newer layout")
	}
	if _, err = s.SaveDraft(api.Draft{Revision: next.Revision, Text: "text", ReferenceIDs: []string{"stable-reference"}, ReferencePositions: []api.DraftReferencePosition{{ID: "not-selected", Offset: 1}}}); err == nil {
		t.Fatal("accepted unbound reference position")
	}
}

func TestDraftSendSurvivesOlderWriterAndFencesCancellation(t *testing.T) {
	s := NewService(draftEngine{outcome: "accepted"}, nil, nil, nil, nil)
	path := filepath.Join(t.TempDir(), "draft.json")
	if err := s.ConfigureDraft(path); err != nil {
		t.Fatal(err)
	}
	d, err := s.SaveDraft(api.Draft{Text: "retain until acknowledged"})
	if err != nil {
		t.Fatal(err)
	}
	input := api.Submission{ID: "original", Text: d.Text}
	cancelled, stop := context.WithCancel(t.Context())
	stop()
	if err := s.reserveDraftSend(cancelled, input, d.Revision); err == nil || s.draftSend != nil {
		t.Fatal("cancelled admission published an intent")
	}
	ready, release := make(chan struct{}), make(chan struct{})
	complete := make(chan error, 1)
	aborted := errors.New("previous save stopped")
	go func() {
		complete <- localstate.Write(path, localstate.PrepareWrite(func() (any, error) {
			close(ready)
			<-release
			return nil, aborted
		}))
	}()
	<-ready
	time.AfterFunc(2200*time.Millisecond, func() { close(release) })
	err = s.reserveDraftSend(t.Context(), input, d.Revision)
	if e := <-complete; !errors.Is(e, aborted) {
		t.Fatal(e)
	}
	if err != nil || s.draftSend == nil || s.draftSend.ID != input.ID {
		t.Fatalf("intent not durable: %v", err)
	}
	reopened := NewService(draftEngine{}, nil, nil, nil, nil)
	if err := reopened.ConfigureDraft(path); err != nil || reopened.draftSend == nil || reopened.draftSend.ID != input.ID || reopened.draft.Text != input.Text {
		t.Fatalf("draft or intent changed: %v", err)
	}
}
