package caelis

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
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
	s.tools = &api.ToolConnection{
		ResidentName: func(string) string { return "小北" },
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
	const contextPrefix = "## Resident context\nResident assistant name: \"小北\".\n\n## End resident context\n\n[private seed]\n"
	if modelText != contextPrefix+in.ModelInputText() || source != "user" {
		t.Fatal(modelText)
	}
	if s.state.ContextInputs[in.ID] != len(in.ModelQuotePrefix())+len(contextPrefix) {
		t.Fatal("visible input prefix not tracked")
	}
	reopened := New(Options{Directory: filepath.Dir(s.path)})
	reopened.client = s.client
	reopened.tools = &api.ToolConnection{ResidentName: func(string) string { return "重开的名字" }}
	if receipt, err := reopened.Submit(t.Context(), in, nil); err != nil || receipt.Outcome != "accepted" || calls != 1 {
		t.Fatalf("original input or receipt was regenerated on reopen: %+v %v, posts=%d", receipt, err, calls)
	}
	v := reopened.state.Views[reopened.state.Session.SessionId]
	v.Items = append(v.Items, api.Item{ID: "quoted-user", Kind: "user", TurnKey: "original-turn", Text: modelText})
	found := false
	for _, item := range reopened.Snapshot().Items {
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
