package websurface

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"
	"testing/fstest"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/bot"
	"github.com/caelis-labs/caelis-bot/internal/replyroute"
)

type replyDestinationEngine struct{ api.Engine }

func (replyDestinationEngine) Close(context.Context) error { return nil }

func (replyDestinationEngine) Snapshot() api.Snapshot {
	return api.Snapshot{RuntimeOwner: "web-fixture-conversation", Connection: "ready", CanSteer: true}
}

func (replyDestinationEngine) Submit(_ context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
	return api.Receipt{ID: in.ID, Outcome: "accepted"}, nil
}

func TestWebMainChatReadAndDraftPreservePhoneDestination(t *testing.T) {
	engine := replyDestinationEngine{}
	initial := testServer(t, engine)
	initial.Close() // Configure the service before any Web observer reads it.
	service := initial.services.Backend
	root := t.TempDir()
	service.ConfigureChat(filepath.Join(root, "chat.sqlite"))
	if err := service.ConfigureDraft(filepath.Join(root, "draft.json")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Shutdown() })
	routes, err := replyroute.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	resident, err := bot.NewForRuntime(filepath.Join(root, "bot.json"), "fixture", nil)
	if err != nil {
		t.Fatal(err)
	}
	resident.BindEngine(engine)
	resident.ConfigureReplyRoutes(routes)
	service.SetUserSubmitter(resident.SubmitUser)
	phone := replyroute.Endpoint{Channel: "weixin", Binding: "web-fixture-pair"}
	owner := replyroute.Session(engine.Snapshot())
	receipt, err := backend.SubmitRemote(replyroute.WithSource(t.Context(), phone), service, api.Submission{ID: "weixin-entry", Text: "Weixin prompt"}, nil)
	if err != nil || receipt.Outcome != "accepted" {
		t.Fatal(receipt, err)
	}
	service.ObserveChat(api.Snapshot{RuntimeOwner: owner, Items: []api.Item{
		{ID: "reply-to-weixin", Kind: "assistant", Text: "Weixin reply", Status: "completed"},
		{ID: "late-worker", Kind: "assistant", Text: "Worker result", Status: "completed"},
	}})
	server, err := New(initial.config, initial.services, fstest.MapFS{"web.html": {Data: []byte("CaelisBot")}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	client := pairClient(t, server)
	read := func() []api.Item {
		t.Helper()
		w := client.request("/api/v1/conversation/chat-snapshot", map[string]any{"args": []any{0, "", ""}})
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		var response struct {
			Value api.ChatUpdate `json:"value"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		return response.Value.Snapshot.Items
	}
	assertChat := func(expected ...string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			items := read()
			var found []string
			for _, item := range items {
				if slices.Contains(expected, item.Text) {
					found = append(found, item.Text)
				}
			}
			if slices.Equal(found, expected) {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("Web history does not show originals in order, expected %v, got %+v", expected, read())
	}
	assertChat("Weixin prompt", "Weixin reply", "Worker result")
	if !client.claim(t, false) {
		t.Fatal("Web composer claim failed")
	}
	w := client.request("/api/v1/conversation/save-draft", map[string]any{"id": "draft-operation", "args": []any{api.Draft{Text: "isolated draft"}}})
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if _, ok := routes.Current(owner, phone); !ok {
		t.Fatal("observing, claiming composer, or drafting took the phone destination")
	}
	w = client.request("/api/v1/conversation/submit", map[string]any{"id": "web-main-reply-destination-operation", "args": []any{api.Submission{ID: "web-prompt", Text: "Web prompt"}}})
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if _, ok := routes.Current(owner, phone); ok {
		t.Fatal("accepted Web composer send did not restore local delivery")
	}
	assertChat("Weixin prompt", "Weixin reply", "Worker result", "Web prompt")
}

type quoteRouteEngine struct {
	replyDestinationEngine
	owner  string
	last   api.Submission
	refuse bool
}

func (e *quoteRouteEngine) Snapshot() api.Snapshot {
	return api.Snapshot{RuntimeOwner: e.owner, ChatOwner: e.owner, Connection: "ready", CanSend: true}
}
func (e *quoteRouteEngine) Submit(_ context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
	e.last = in
	if e.refuse {
		return api.Receipt{ID: in.ID, Outcome: "rejected"}, nil
	}
	return api.Receipt{ID: in.ID, Outcome: "accepted", ChatOwner: e.owner}, nil
}

func TestAppAndWebQuoteOriginalResidentFallbackTakesOverOnlyOnAcceptance(t *testing.T) {
	for _, surface := range []string{"desktop", "web"} {
		t.Run(surface, func(t *testing.T) {
			current, original := &quoteRouteEngine{owner: "current-conversation"}, &quoteRouteEngine{owner: "original-conversation"}
			initial := testServer(t, current)
			initial.Close()
			service := initial.services.Backend
			root := t.TempDir()
			service.ConfigureChat(filepath.Join(root, "chat.sqlite"))
			t.Cleanup(func() { _ = service.Shutdown() })
			service.SetResidentEngines(func() []api.Engine { return []api.Engine{current, original} })
			routes, err := replyroute.Open(root)
			if err != nil {
				t.Fatal(err)
			}
			service.SetReplyRoutes(routes)
			// No resident submitter is registered for the old engine, so an
			// original quote exercises the production fallback.
			phone := replyroute.Endpoint{Channel: "telegram", Binding: "isolated"}
			for _, e := range []*quoteRouteEngine{current, original} {
				if r, err := routes.Submit(replyroute.WithSource(t.Context(), phone), e, api.Submission{ID: "phone-" + e.owner}, nil); err != nil || r.Outcome != "accepted" {
					t.Fatal(r, err)
				}
			}
			const nativeID = "old-answer"
			service.ObserveChat(api.Snapshot{ChatOwner: original.owner, Items: []api.Item{
				{ID: nativeID, ChatOwner: original.owner, Text: "original answer", Kind: "assistant", Status: "completed"},
			}})
			var send func(api.Submission) api.Receipt
			if surface == "desktop" {
				send = func(in api.Submission) api.Receipt {
					r, err := service.Submit(t.Context(), in)
					if err != nil {
						t.Fatal(err)
					}
					return r
				}
			} else {
				server, err := New(initial.config, initial.services, fstest.MapFS{"web.html": {Data: []byte("fixture")}})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(server.Close)
				client := pairClient(t, server)
				if !client.claim(t, false) {
					t.Fatal("composer unavailable")
				}
				send = func(in api.Submission) api.Receipt {
					w := client.request("/api/v1/conversation/submit", map[string]any{"id": "op-" + in.ID, "args": []any{in}})
					var reply struct{ Value api.Receipt }
					if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &reply) != nil {
						t.Fatal(w.Code, w.Body.String())
					}
					return reply.Value
				}
			}
			submit := func(id string) api.Receipt {
				return send(api.Submission{ID: id, Text: "reply to original", Quoted: &api.QuotedMessage{LocalID: api.ChatID(original.owner, nativeID), Text: "original answer", Role: "assistant"}})
			}
			original.refuse = true
			if r := submit("fail-original"); r.Outcome != "rejected" {
				t.Fatal(r)
			}
			if _, ok := routes.Current(original.owner, phone); !ok {
				t.Fatal("failed quote took over")
			}
			original.refuse = false
			if r := submit("accept-original"); r.Outcome != "accepted" {
				t.Fatal(r)
			}
			if original.last.SystemOwner != original.owner || original.last.Quoted == nil || current.last.ID != "phone-"+current.owner {
				t.Fatalf("quote did not go to its original conversation: original=%+v current=%+v", original.last, current.last)
			}
			if _, ok := routes.Current(original.owner, replyroute.Endpoint{Channel: "local"}); !ok {
				t.Fatal("accepted quote did not take over locally")
			}
			if _, ok := routes.Current(current.owner, phone); !ok {
				t.Fatal("accepted old quote changed a different session")
			}
		})
	}
}
