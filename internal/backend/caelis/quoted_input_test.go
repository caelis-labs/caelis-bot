package caelis

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

func TestQuotedCaelisInputReachesNativePromptAndProjectsOnlyBody(t *testing.T) {
	var modelText, target, source string
	calls := 0
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		var request wire.PromptRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		modelText, target, source = value(request.Input), r.URL.Path, value(request.SourceKind)
		calls++
		writeFixture(w, wire.CommandResult{OperationId: value(request.OperationId), Outcome: "accepted", Target: &wire.CommandTarget{TurnId: pointer("original-turn")}})
	})
	s.state.StoreID, s.state.PrincipalID = "synthetic-store", "original-principal"
	s.tools = &api.ToolConnection{
		PrepareContext: func(context.Context) (api.ContextSeed, error) {
			return api.ContextSeed{Text: "[private seed]\n"}, nil
		},
	}
	in := api.Submission{ID: "quoted-caelis", Text: "本次正文", Quoted: &api.QuotedMessage{Role: "user", Text: "旧问题", Excerpt: true}}
	foreign := in
	foreign.SystemOwner = "unrelated-session"
	if receipt, err := s.Submit(t.Context(), foreign, nil); err != nil || !receipt.Deferred || calls != 0 {
		t.Fatal("unrelated owner reached native HTTP", receipt, err, calls)
	}
	in.SystemOwner = s.Snapshot().RuntimeOwner
	if in.SystemOwner == "" {
		t.Fatal("native Session fixture has no owner")
	}
	if receipt, err := s.Submit(t.Context(), in, nil); err != nil || receipt.Outcome != "accepted" {
		t.Fatal(receipt, err)
	}
	if calls != 1 || target != "/api/control/v1/sessions/"+idPath(string(s.state.Session.SessionId))+"/prompt" {
		t.Fatal("native Session did not receive exactly one original input", target, calls)
	}
	const contextPrefix = "[private seed]\n"
	if modelText != contextPrefix+in.ModelInputText() || source != "user" {
		t.Fatal(modelText)
	}
	if s.state.ContextInputs[in.ID] != len(in.ModelQuotePrefix())+len(contextPrefix) {
		t.Fatal("visible input prefix not tracked")
	}
	reopened := New(Options{Directory: filepath.Dir(s.path)})
	reopened.client = s.client
	if receipt, err := reopened.Submit(t.Context(), in, nil); err != nil || receipt.Outcome != "accepted" || calls != 1 {
		t.Fatalf("original input or receipt was regenerated on reopen: %+v %v, posts=%d", receipt, err, calls)
	}
	v := reopened.state.Views[reopened.state.Session.SessionId]
	v.Items = append(v.Items, api.Item{ID: "quoted-user", Kind: "user", TurnKey: "original-turn", Text: modelText},
		api.Item{ID: "completed-answer", Kind: "assistant", TurnKey: "original-turn", Text: "final reply", Status: "completed"})
	found := false
	view := reopened.Snapshot()
	if view.ChatOwner == "" || view.LastReceipt.ChatOwner != view.ChatOwner {
		t.Fatal("terminal native receipt lost its original ChatOwner", view)
	}
	for _, item := range view.Items {
		if item.ID == "completed-answer" && item.ChatOwner != view.ChatOwner {
			t.Fatal("final reply lost its original ChatOwner", item)
		}
		if item.ID == "quoted-user" {
			found = true
			if item.Text != in.Text {
				t.Fatalf("quoted wrapper leaked to chat: %q", item.Text)
			}
		}
	}
	if !found {
		t.Fatal("quoted user item not projected")
	}
	reopened.connected = true
	followup := api.Submission{ID: "next-caelis", Text: "正常跟进"}
	if receipt, err := reopened.Submit(t.Context(), followup, nil); err != nil || receipt.Outcome != "accepted" || calls != 2 {
		t.Fatalf("follow-up admission failed: %+v %v, posts=%d", receipt, err, calls)
	}
	if modelText != followup.Text {
		t.Fatalf("follow-up duplicated resident context: %q", modelText)
	}
}

func TestOrderedCaelisInputReachesNativePrompt(t *testing.T) {
	var prompt wire.PromptRequest
	var resource wire.SessionResourceRequest
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/resources") {
			if err := json.NewDecoder(r.Body).Decode(&resource); err != nil {
				t.Error(err)
			}
			data, err := base64.StdEncoding.DecodeString(resource.Data)
			if err != nil || string(data) != "csv fixture" {
				t.Error("wrong uploaded file content", err)
			}
			writeFixture(w, wire.CommandResult{OperationId: value(resource.OperationId), Outcome: wire.OutcomeCommitted,
				SessionResource: &wire.SessionResource{Id: "fixture-resource", SessionId: value(resource.SessionId), Size: len(data), Sha256: resource.Sha256}})
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&prompt); err != nil {
			t.Error(err)
		}
		writeFixture(w, wire.CommandResult{OperationId: value(prompt.OperationId), Outcome: "accepted", Target: &wire.CommandTarget{TurnId: pointer("ordered-turn")}})
	})
	files := []api.InputFile{
		{Name: "picture.png", Path: filepath.Join(t.TempDir(), "picture.png")},
		{Name: "data.csv", Path: filepath.Join(t.TempDir(), "data.csv")},
	}
	for i, data := range []string{"image bytes at the adapter boundary", "csv fixture"} {
		if err := os.WriteFile(files[i].Path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	in := api.Submission{ID: "ordered-caelis", Text: "先看再看结尾", AttachmentOffsets: []int{len("先看"), len("先看再看")}}
	receipt, err := s.Submit(t.Context(), in, files)
	if err != nil || receipt.Outcome != "accepted" {
		t.Fatal(receipt, err)
	}
	parts := prompt.ContentParts
	if value(prompt.Input) != "" || len(parts) != 5 ||
		value(parts[0].Text) != "先看" || parts[1].Type != "image" ||
		value(parts[1].Data) != base64.StdEncoding.EncodeToString([]byte("image bytes at the adapter boundary")) ||
		value(parts[2].Text) != "再看" || !strings.Contains(value(parts[3].Text), "fixture-resource") || value(parts[4].Text) != "结尾" {
		t.Fatal("unexpected typed order", prompt)
	}
}
