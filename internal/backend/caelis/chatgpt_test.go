package caelis

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

const fixtureLogin = "https://auth.openai.com/api/accounts/authorize?state=fixture&redirect_uri=http%3A%2F%2F127.0.0.1%3A1234%2Fauth%2Fcallback"

func TestChatGPTBrowserTarget(t *testing.T) {
	if !validChatGPTLogin(fixtureLogin) {
		t.Fatal("missing browser login")
	}
	for _, bad := range []string{
		strings.Replace(fixtureLogin, "auth.openai.com", "auth.openai.com@example.invalid", 1),
		strings.Replace(fixtureLogin, "127.0.0.1", "example.invalid", 1),
		strings.Replace(fixtureLogin, "callback", "other", 1),
		strings.Replace(fixtureLogin, "authorize", "device", 1),
		fixtureLogin + "&redirect_uri=https://example.invalid",
	} {
		if validChatGPTLogin(bad) {
			t.Fatal("accepted unexpected issuer or callback")
		}
	}
}

func TestChatGPTAccountFlow(t *testing.T) {
	for _, mode := range []string{"success", "lost", "cancel", "refusal", "empty", "old-host", "accepted"} {
		t.Run(mode, func(t *testing.T) {
			var posts, catalogs, reads atomic.Int32
			var original atomic.Value
			release := make(chan struct{})
			settings := setupFixture(t, func(w http.ResponseWriter, r *http.Request) {
				path := strings.TrimPrefix(r.URL.Path, "/api/control/v1")
				if path == "/initialize" && mode != "old-host" {
					writeFixture(w, wire.ServerInfo{ProtocolVersion: 1, ApiVersion: "v1", EnvelopeVersion: "caelis.control.envelope/v1", StoreId: pointer("store"), InstanceId: pointer("setup-instance"), Capabilities: append(append([]string{}, required...), "model-auth-stream-v1", "chatgpt-sign-in-v1")})
					return
				}
				if runtimeFixtureHandshake(w, r) {
					return
				}
				switch {
				case path == "/completion/slash-arguments":
					var body wire.CompletionRequest
					_ = json.NewDecoder(r.Body).Decode(&body)
					command := value(body.Command)
					switch {
					case command == "connect-provider-account":
						writeFixture(w, []wire.SlashArgCandidate{{Value: "codex"}, {Value: "chatgpt"}, {Value: "grok"}})
					case command == "connect-baseurl:chatgpt":
						writeFixture(w, []wire.SlashArgCandidate{{Value: "https://api.openai.com/v1"}})
					case strings.HasPrefix(command, "connect-model:"):
						catalogs.Add(1)
						if mode == "empty" {
							writeFixture(w, []wire.SlashArgCandidate{})
							return
						}
						writeFixture(w, []wire.SlashArgCandidate{{Value: "account-slug", Display: pointer("Account Model")}})
					default:
						t.Error("unexpected catalog")
					}
				case path == "/configuration/connect-model":
					var req struct {
						wire.ConnectModelRequest
						AuthenticateOnly bool `json:"authenticate_only"`
					}
					if json.NewDecoder(r.Body).Decode(&req) != nil || req.Config.Provider != "chatgpt" || r.Header.Get("If-Match") != `"9007199254740993"` {
						t.Error("invalid configuration request")
					}
					op := value(req.OperationId)
					if op == "" || op != r.Header.Get("Idempotency-Key") {
						t.Error("missing operation")
					}
					if posts.Add(1) != 1 {
						if req.AuthenticateOnly || op == original.Load() || req.Config.Model != "account-slug" || value(req.Config.BaseUrl) != "https://api.openai.com/v1" || req.Config.ApiKey != nil {
							t.Error("wrong account selection")
						}
						writeFixture(w, wire.CommandResult{OperationId: op, Outcome: "committed"})
						return
					}
					original.Store(op)
					if !req.AuthenticateOnly || req.Config.Model != "" || req.Config.BaseUrl != nil || req.Config.ApiKey != nil || r.Header.Get("Accept") != "text/event-stream" {
						t.Error("must authenticate without overrides")
					}
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprintf(w, "event: model_authentication\ndata: {\"operation_id\":%q,\"sequence\":\"1\",\"phase\":\"waiting_for_browser\",\"verification_url\":%q}\n\n", op, fixtureLogin)
					w.(http.Flusher).Flush()
					select {
					case <-r.Context().Done():
						return
					case <-release:
					}
					if mode == "lost" {
						return
					}
					outcome := "committed"
					if mode == "refusal" {
						outcome = "rejected"
					}
					if mode == "accepted" {
						outcome = "accepted"
					}
					fmt.Fprintf(w, "event: model_authentication\ndata: {\"operation_id\":%q,\"sequence\":\"2\",\"phase\":\"finished\",\"result\":{\"operation_id\":%q,\"outcome\":%q,\"error_kind\":\"chatgpt_listener\",\"detail\":\"PRIVATE\"}}\n\n", op, op, outcome)
				case strings.HasPrefix(path, "/operations/"):
					reads.Add(1)
					if r.Method != "GET" || path != "/operations/"+original.Load().(string) {
						t.Error("wrong receipt")
					}
					writeFixture(w, wire.CommandResult{OperationId: original.Load().(string), Outcome: "committed"})
				default:
					t.Error("unexpected request")
				}
			})
			s := &Connections{}
			defer s.Close()
			ctx := t.Context()
			v, err := s.Start(ctx, settings, api.RuntimeConnectionInput{Kind: "account", Choice: "chatgpt", Model: "invented", APIKey: "PRIVATE", BaseURL: "https://example.invalid"})
			if mode == "old-host" {
				if err == nil || posts.Load() != 0 {
					t.Fatal("missing capability allowed sign-in")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			v = waitConnection(t, s, v.ID, "authorization")
			if v.Authorization == nil || v.Authorization.URL != fixtureLogin || v.Authorization.CanSubmit || catalogs.Load() != 0 || len(v.Models) != 0 {
				t.Fatal("authorization step")
			}
			if mode == "cancel" {
				if err := s.Cancel(ctx, v.ID); err != nil {
					t.Fatal(err)
				}
				v = waitConnection(t, s, v.ID, "unknown")
				if v.Authorization != nil || posts.Load() != 1 || catalogs.Load() != 0 {
					t.Fatal("cancel replayed")
				}
				return
			}
			close(release)
			switch mode {
			case "refusal", "empty":
				v = waitConnection(t, s, v.ID, "failed")
				if v.Authorization != nil || strings.Contains(v.Message, "PRIVATE") || mode == "refusal" && v.Reason != "callbackUnavailable" || mode == "empty" && v.Reason != "noNewModels" {
					t.Fatal("incorrect recovery", v.Reason)
				}
				return
			case "accepted", "lost":
				v = waitConnection(t, s, v.ID, "unknown")
				if catalogs.Load() != 0 {
					t.Fatal("unconfirmed login allowed model selection")
				}
				v, err = s.Wait(ctx, v.ID, -1)
				if err != nil || reads.Load() != 1 {
					t.Fatal("receipt read", err)
				}
			default:
				v = waitConnection(t, s, v.ID, "models")
			}
			if v.Stage != "models" || v.Authorization != nil || len(v.Models) != 1 || v.Models[0].Name != "Account Model" || posts.Load() != 1 || catalogs.Load() != 1 {
				t.Fatal("login did not lead to account picker", v.Stage)
			}
			action := api.RuntimeFlowAction{ID: v.ID, Revision: v.Revision, Action: "connect", Input: api.RuntimeFlowInput{Model: "invented"}}
			if _, err := s.Advance(ctx, action); err == nil {
				t.Fatal("unoffered model")
			}
			action.Input.Model = v.Models[0].ID
			if _, err := s.Advance(ctx, action); err != nil {
				t.Fatal(err)
			}
			waitConnection(t, s, v.ID, "complete")
			if posts.Load() != 2 || catalogs.Load() != 1 {
				t.Fatal("replayed command")
			}
		})
	}
}
