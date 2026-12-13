package caelis

import (
	"encoding/base64"
	"encoding/json"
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
			s, creates, _ := continuityFixture(t, nil, func(w http.ResponseWriter, req *http.Request) {
				switch req.Method + " " + req.URL.Path {
				case "POST /api/control/v1/sessions/main/resources":
					uploads.Add(1)
					var file wire.SessionResourceRequest
					if json.NewDecoder(req.Body).Decode(&file) != nil || file.Data != base64.StdEncoding.EncodeToString([]byte(body)) {
						t.Error("wrong original upload")
					}
					writeFixture(w, wire.CommandResult{OperationId: value(file.OperationId), Outcome: "committed", SessionResource: &wire.SessionResource{Id: "resource", SessionId: "main", Size: len(body), Sha256: file.Sha256}})
				case "POST /api/control/v1/sessions/main/prompt":
					prompts.Add(1)
					var p wire.PromptRequest
					if json.NewDecoder(req.Body).Decode(&p) != nil || len(p.ContentParts) != 2 ||
						!strings.HasPrefix(value(p.ContentParts[0].Text), "keep this file") || !strings.Contains(value(p.ContentParts[1].Text), `resource_id="resource"`) {
						t.Error("native prompt lost its resource")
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
			if err != nil || first.Outcome != "accepted" || first.ChatOwner == "" || first.Replayed {
				t.Fatal(first, err)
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
				if got, err := submit(); err != nil || got.Outcome != "accepted" || got.ChatOwner != first.ChatOwner || !got.Replayed {
					t.Fatal("lost original receipt", got, err)
				}
				if got, err := backend.SubmitRemote(replyroute.WithSource(ctx, replyroute.Endpoint{Channel: "telegram", Binding: "different-pair"}), svc, in, files); err != nil || got.Outcome != "rejected" {
					t.Fatal("wrong pairing accepted", got, err)
				}
				if a, err := svc.BotConversationActivity(ctx, "", first.ChatOwner, at); err != nil || !a.LastUser.Equal(at) || a.Recent != 1 ||
					prompts.Load() != 1 || uploads.Load() != 1 || creates.Load() != 1 || observed.Load() != 1 {
					t.Fatal("replayed effect or changed original activity", a, err)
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
