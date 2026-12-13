package caelis

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/bot"
	"github.com/caelis-labs/caelis-bot/internal/replyroute"
	"github.com/caelis-labs/caelis-bot/internal/workerfiles"
)

func TestRenewalKeepsOriginalReceiptAndAttachment(t *testing.T) {
	for _, channel := range []string{"desktop", "telegram"} {
		t.Run(channel, func(t *testing.T) {
			const body = "original file bytes"
			var uploads, prompts, observed atomic.Int32
			received := make(chan wire.PromptRequest, 1)
			s, creates, _ := continuityFixture(t, nil, func(w http.ResponseWriter, req *http.Request) {
				switch req.Method + " " + req.URL.Path {
				case "POST /api/control/v1/sessions/main/resources":
					uploads.Add(1)
					t.Error("resident attachment was uploaded as a resource")
					http.NotFound(w, req)
				case "POST /api/control/v1/sessions/main/prompt":
					var p wire.PromptRequest
					if err := json.NewDecoder(req.Body).Decode(&p); err != nil {
						t.Error(err)
						http.Error(w, "invalid prompt", http.StatusBadRequest)
						return
					}
					if prompts.Add(1) == 1 {
						received <- p
					}
					writeFixture(w, wire.CommandResult{OperationId: value(p.OperationId), Outcome: "accepted", Target: &wire.CommandTarget{TurnId: pointer("turn")}})
				case "GET /api/control/v1/sessions/main/state":
					writeFixture(w, wire.SessionState{SessionId: "main", Run: wire.RunState{TurnId: pointer("turn"), Status: pointer("completed")}})
				default:
					t.Errorf("unexpected native request %s %s", req.Method, req.URL.Path)
					http.NotFound(w, req)
				}
			})
			s.state.StoreID = "store"
			root := t.TempDir()
			file := api.InputFile{Name: "old.txt", Path: filepath.Join(root, "old.txt")}
			if err := os.WriteFile(file.Path, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			files := []api.InputFile{file}
			in := api.Submission{ID: "old-request", Text: "keep this file", FileIDs: []string{"old-file"}}
			endpoint := replyroute.Endpoint{Channel: "telegram", Binding: "first-pair"}
			ctx := t.Context()
			open := func(engine *Session) (*backend.Service, *replyroute.Store) {
				routes, err := replyroute.Open(root)
				if err != nil {
					t.Fatal(err)
				}
				svc := backend.NewService(engine, func([]string) ([]api.InputFile, error) { return files, nil }, func([]string) error { return nil }, nil, nil)
				if err := svc.ConfigureDraft(filepath.Join(root, "draft.json")); err != nil {
					t.Fatal(err)
				}
				svc.ConfigureChat(filepath.Join(root, "chat.sqlite"))
				svc.SetReplyRoutes(routes)
				backend.ObserveSubmissions(svc, func(api.Submission, []api.InputFile, api.Receipt) { observed.Add(1) })
				backend.ConfigureWorkerInputs(svc, filepath.Join(root, "uploads"))
				svc.ConfigureUploadArtifactCopies(workerfiles.OpenOutputs(filepath.Join(root, "copies")))
				return svc, routes
			}
			svc, routes := open(s)
			submit := func() (api.Receipt, error) {
				if channel == "desktop" {
					return svc.Submit(ctx, in)
				}
				return backend.SubmitRemote(replyroute.WithSource(ctx, endpoint), svc, in, files)
			}
			first, err := submit()
			if err != nil || first.ID != in.ID || first.Outcome != "accepted" || first.ChatOwner == "" || first.Replayed {
				t.Fatal(first, err)
			}
			// The resident reads a private copy scoped to the original session
			// and operation. Verify the path actually passed to the native prompt.
			staged := filepath.Join(filepath.Dir(s.path), residentInputs, digest([]byte("main\x00"+in.ID)), "0-"+file.Name)
			select {
			case p := <-received:
				if value(p.OperationId) != in.ID || value(p.SessionId) != "main" || len(p.ContentParts) != 2 ||
					!strings.HasPrefix(value(p.ContentParts[0].Text), in.Text) || p.ContentParts[1].Type != "text" ||
					!strings.Contains(value(p.ContentParts[1].Text), fmt.Sprintf("path=%q", filepath.ToSlash(staged))) {
					t.Fatal("native prompt lost its original operation or staged file")
				}
			default:
				t.Fatal("missing native prompt")
			}
			if data, err := os.ReadFile(staged); err != nil || string(data) != body {
				t.Fatal("wrong staged bytes", err)
			}
			// Project a historical native echo before starting the daily scheduler.
			at := time.Now().Add(-96 * time.Hour).Truncate(time.Microsecond)
			svc.ObserveChat(api.Snapshot{ChatOwner: first.ChatOwner, Items: []api.Item{{ID: "native", RequestID: in.ID, ChatOwner: first.ChatOwner, TurnKey: "turn", Kind: "user", Status: "completed", SeenAt: at.UnixMicro(), Text: in.Text}}})
			if a, err := svc.BotConversationActivity(ctx, "", first.ChatOwner, at); err != nil || !a.First.Equal(at) || a.Recent != 1 {
				t.Fatal("missing original activity", a, err)
			}
			original := svc.ChatSnapshot(0, "", "").Snapshot.Items
			if len(original) != 1 || len(original[0].Artifacts) != 1 || original[0].Artifacts[0].ID == "" {
				t.Fatal("missing original attachment handle")
			}
			handle := original[0].Artifacts[0].ID
			bind := func(engine *Session) *bot.Runtime {
				r, err := bot.NewForRuntime(filepath.Join(root, "bot.json"), "caelis", nil)
				if err != nil {
					t.Fatal(err)
				}
				r.ConfigureReplyRoutes(routes)
				r.ConfigureIdleConversation(svc.BotConversationActivity)
				r.BindEngine(engine)
				svc.SetUserSubmitter(r.SubmitUser)
				return r
			}
			r := bind(s)
			if err := r.Tick(ctx); err != nil || creates.Load() != 1 || s.ConversationState().Session != "next" {
				t.Fatal("did not renew", err, creates.Load())
			}
			check := func() {
				t.Helper()
				if got, err := submit(); err != nil || got.ID != in.ID || got.Outcome != first.Outcome || got.ChatOwner != first.ChatOwner || !got.Replayed {
					t.Fatal("lost original receipt", got, err)
				}
				if got, err := backend.SubmitRemote(replyroute.WithSource(ctx, replyroute.Endpoint{Channel: "telegram", Binding: "different-pair"}), svc, in, files); err != nil || got.Outcome != "rejected" {
					t.Fatal("wrong pairing accepted", got, err)
				}
				t.Logf("prompts=%d resources=%d creates=%d observed=%d", prompts.Load(), uploads.Load(), creates.Load(), observed.Load())
				if prompts.Load() != 1 || uploads.Load() != 0 || creates.Load() != 1 || observed.Load() != 1 {
					t.Fatal("replay repeated a submission effect")
				}
				if a, err := svc.BotConversationActivity(ctx, "", first.ChatOwner, at); err != nil ||
					!a.First.Equal(at) || !a.LastUser.Equal(at) || a.Recent != 1 || a.Prior != 0 {
					t.Fatal("replay changed original activity", a, err)
				}
			}
			check()
			if err := svc.Shutdown(); err != nil {
				t.Fatal(err)
			}
			restored := New(Options{Directory: filepath.Dir(s.path)})
			if restored.loadErr != nil || restored.ConversationState().Session != "next" {
				t.Fatal("lost successor on restart", restored.loadErr)
			}
			svc, routes = open(restored)
			defer svc.Shutdown()
			bind(restored)
			check()
			if err := os.Remove(file.Path); err != nil {
				t.Fatal(err)
			}
			items := svc.ChatSnapshot(0, "", "").Snapshot.Items
			if len(items) != 1 || items[0].ChatOwner != first.ChatOwner || items[0].Status != "completed" ||
				len(items[0].Artifacts) != 1 || items[0].Artifacts[0].ID != handle {
				t.Fatal("lost the original attachment after restart", len(items))
			}
			copy, err := backend.ResolveRemoteArtifactCopy(svc, handle)
			if err != nil || copy.Name != file.Name {
				t.Fatal("old file handle no longer resolves", err)
			}
			if data, err := os.ReadFile(copy.Path); err != nil || string(data) != body {
				t.Fatal("retained attachment changed", err)
			}
		})
	}
}
