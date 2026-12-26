//go:build webfixture

package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/desktop"
)

func TestFusionRendererCalls(t *testing.T) {
	root := t.TempDir()
	selected, original := newFusionOwner(root, "B"), newFusionOwner(root, "A")
	b, surface, err := desktop.NewWebFixture(root, selected)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Shutdown()
	b.SetResidentEngines(func() []api.Engine { return []api.Engine{original, selected} })
	original.observe, selected.observe = b.ObserveChat, b.ObserveChat
	mux := http.NewServeMux()
	serveFusionNative(mux, b, surface)
	call := func(method string, status int, result any, args ...any) {
		t.Helper()
		body, err := json.Marshal(map[string]any{"method": method, "args": args})
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/fixture/native", bytes.NewReader(body)))
		if w.Code != status {
			t.Fatalf("%s: got %d, want %d", method, w.Code, status)
		}
		if result != nil {
			if err := json.Unmarshal(w.Body.Bytes(), result); err != nil {
				t.Fatal(err)
			}
		}
	}

	const prefix = "github.com/caelis-labs/caelis-bot/internal/"
	var display desktop.DisplayState
	call(prefix+"desktop.Renderer.DisplayPreferences", http.StatusOK, &display)
	if display.Revision == 0 || display != surface.DisplayPreferences() {
		t.Fatal("native chat cannot initialize without display preferences")
	}
	draft := api.Draft{Text: "fixture draft"}
	call(prefix+"backend.Service.SaveDraft", http.StatusNotFound, nil, draft)
	call(prefix+"desktop.Renderer.SaveDraft", http.StatusNotFound, nil, draft)
	call(prefix+"backend.Renderer.Shutdown", http.StatusNotFound, nil)
	call(prefix+"backend.Renderer.SaveDraft", http.StatusBadRequest, nil, draft, "extra")
	var saved, read api.Draft
	call(prefix+"backend.Renderer.SaveDraft", http.StatusOK, &saved, draft)
	call(prefix+"backend.Renderer.Draft", http.StatusOK, &read)
	if saved.Revision != 1 || read.Revision != saved.Revision || read.Text != draft.Text {
		t.Fatal("the original draft must reach the backend exactly once")
	}

	// The adapter must attach the original owner, even when another
	// connection is selected and the displayed item has the same local ID.
	for _, owner := range []*fusionOwner{selected, original} {
		owner.observeItem(api.Item{ID: "shared", Kind: "assistant", Text: "card", Status: "completed"})
	}
	deadline := time.Now().Add(4 * time.Second)
	for len(b.ChatSnapshot(0, "", "").Snapshot.Items) != 2 {
		if time.Now().After(deadline) {
			t.Fatal("the two native cards were not projected independently")
		}
		time.Sleep(10 * time.Millisecond)
	}
	source := api.ChatID(original.owner, "shared")
	var receipt api.Receipt
	call(prefix+"backend.Renderer.SubmitChatAnswers", http.StatusOK, &receipt, "answer", "choice", source)
	if receipt.ID != "answer" || receipt.Outcome != "accepted" || len(original.deliveries) != 1 ||
		original.deliveries[0].Fence != original.owner || len(selected.deliveries) != 0 {
		t.Fatal("a card reply must reach only its original resident")
	}
}
