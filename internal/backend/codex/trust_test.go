package codex

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func trustSessionFixture(t *testing.T, initial string) (*Session, func() (int, []string)) {
	t.Helper()
	root := t.TempDir()
	directory := filepath.Join(root, "Notebook")
	s := NewSession(SessionOptions{Directory: directory, StateFile: filepath.Join(root, "binding.json")})
	if err := s.ConfigureBotTools(&api.ToolConnection{Command: "/fixture/bot", NotebookDirectory: directory}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	level := initial
	userVersion := "active-user-version"
	writes := 0
	methods := []string{}
	var peers []net.Conn
	s.start = func(context.Context, Options) (*Client, error) {
		a, b := net.Pipe()
		mu.Lock()
		peers = append(peers, b)
		mu.Unlock()
		go func() {
			defer b.Close()
			dec, enc := json.NewDecoder(b), json.NewEncoder(b)
			for {
				var m wireMessage
				if dec.Decode(&m) != nil {
					return
				}
				if m.Method == "" {
					continue
				}
				mu.Lock()
				methods = append(methods, m.Method)
				var result any = map[string]any{}
				var nativeErr *NativeError
				disconnect := false
				switch m.Method {
				case "account/read":
					result = map[string]any{"account": map[string]string{"type": "apiKey"}, "requiresOpenaiAuth": true}
				case "config/read":
					if level == "read_failure" {
						nativeErr = &NativeError{Code: -32603, Message: "synthetic private configuration"}
						break
					}
					projects := map[string]any{}
					if level != "" && level != "concurrent_untrusted" && level != "missing_version" {
						trust := level
						if level == "trusted_policy" || level == "trusted_with_disabled_ancestor" {
							trust = "trusted"
						}
						path := directory
						if level == "ancestor_trusted" || level == "enabled_ancestor" {
							path, trust = root, "trusted"
						}
						projects[path] = map[string]string{"trust_level": trust}
					}
					reason := ""
					if level == "trusted_policy" {
						reason = "disabled by organization policy"
					} else if level != "trusted" && level != "enabled_ancestor" {
						reason = "untrusted"
					}
					layers := []any{map[string]any{"name": map[string]string{"type": "project", "dotCodexFolder": filepath.Join(directory, ".codex")}, "disabledReason": reason}}
					if level == "trusted_with_disabled_ancestor" {
						layers = []any{
							map[string]any{"name": map[string]string{"type": "project", "dotCodexFolder": filepath.Join(directory, ".codex")}},
							map[string]any{"name": map[string]string{"type": "project", "dotCodexFolder": filepath.Join(root, ".codex")}, "disabledReason": "ancestor checkout is untrusted"},
						}
					}
					if level != "missing_version" {
						layers = append(layers,
							map[string]any{"name": map[string]string{"type": "user", "profile": "fixture"}, "version": userVersion},
							map[string]any{"name": map[string]string{"type": "user"}, "version": "base-user-version"},
						)
					}
					result = map[string]any{"config": map[string]any{"projects": projects}, "layers": layers}
				case "config/batchWrite":
					// A process exit now must leave enough evidence for the next
					// connection to read back trust without another mutation.
					var checkpoint binding
					data, err := os.ReadFile(s.opts.StateFile)
					if err != nil || json.Unmarshal(data, &checkpoint) != nil || !checkpoint.TrustWriteUnknown {
						t.Errorf("trust write reached the server before its durable intent: %v", err)
					}
					if level == "write_unknown" || level == "write_oversized" {
						writes++
						if level == "write_oversized" {
							result = map[string]string{"padding": strings.Repeat("x", maxWireFrame)}
						} else {
							disconnect = true
						}
						break
					}
					if level == "unconfirmed_readback" || level == "ancestor_readback" {
						writes++
						if level == "ancestor_readback" {
							level = "enabled_ancestor"
						}
						break
					}
					if level == "write_policy" {
						nativeErr = &NativeError{Code: -32603, Message: "organization policy denies this project"}
						break
					}
					var params struct {
						Edits []struct {
							KeyPath       string `json:"keyPath"`
							Value         string `json:"value"`
							MergeStrategy string `json:"mergeStrategy"`
						} `json:"edits"`
						Reload          bool   `json:"reloadUserConfig"`
						ExpectedVersion string `json:"expectedVersion"`
					}
					_ = json.Unmarshal(m.Params, &params)
					if len(params.Edits) != 1 || params.Edits[0].KeyPath != "projects."+strconvQuoteConfigKey(directory)+".trust_level" || params.Edits[0].Value != "trusted" || params.Edits[0].MergeStrategy != "replace" || !params.Reload || params.ExpectedVersion != userVersion {
						t.Errorf("unsafe trust edit: %+v", params)
					}
					writes++
					if level == "concurrent_untrusted" {
						level, userVersion = "untrusted", "user-edited-version"
						if params.ExpectedVersion != "" {
							nativeErr = &NativeError{Code: -32600, Message: "Configuration was modified since last read", Data: raw(map[string]string{"config_write_error_code": "configVersionConflict"})}
							break
						}
					}
					level = "trusted"
				case "thread/start", "thread/resume", "thread/read":
					result = map[string]any{"thread": nativeThread{ID: "resident"}, "model": "fixture"}
				}
				mu.Unlock()
				if disconnect {
					return // Dispatched mutation, no response: the original outcome is unknown.
				}
				if nativeErr != nil {
					_ = enc.Encode(wireMessage{ID: m.ID, Error: nativeErr})
				} else {
					_ = enc.Encode(wireMessage{ID: m.ID, Result: raw(result)})
				}
			}
		}()
		return &Client{rpc: newTransportOptions(a, nil, true)}, nil
	}
	t.Cleanup(func() {
		_ = s.Close(context.Background())
		mu.Lock()
		defer mu.Unlock()
		for _, peer := range peers {
			_ = peer.Close()
		}
	})
	return s, func() (int, []string) {
		mu.Lock()
		defer mu.Unlock()
		return writes, append([]string(nil), methods...)
	}
}

func TestBotWorkspaceTrustGate(t *testing.T) {
	for _, tc := range []struct {
		name, initial, decision string
		wantWrites, wantThreads int
	}{
		{"absent", "", "", 1, 1},
		{"ancestor_trusted_but_project_disabled", "ancestor_trusted", "", 1, 1},
		{"ancestor_trusted_and_project_enabled", "enabled_ancestor", "", 0, 1},
		{"trusted", "trusted", "", 0, 1},
		{"untrusted_accept", "untrusted", "accept", 1, 1},
		{"untrusted_decline", "untrusted", "decline", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, observe := trustSessionFixture(t, tc.initial)
			if err := s.Connect(t.Context()); err != nil {
				t.Fatal(err)
			}
			if tc.decision != "" {
				state := s.Snapshot()
				writes, _ := observe()
				if state.Connection == "ready" || len(state.Approvals) != 1 || state.Approvals[0].Status != "pending" || writes != 0 {
					t.Fatal("untrusted project initialized before native decision", state.Connection, state.Approvals, writes)
				}
				if err := s.Decide(t.Context(), api.Decision{ID: state.Approvals[0].ID, Choice: tc.decision}); err != nil {
					t.Fatal(err)
				}
			}
			writes, methods := observe()
			if writes != tc.wantWrites {
				t.Fatal("trust writes", writes, tc.wantWrites)
			}
			threads := 0
			for _, method := range methods {
				if method == "thread/start" || method == "thread/resume" {
					threads++
				}
			}
			if threads != tc.wantThreads {
				t.Fatal("resident thread initialization", threads, tc.wantThreads, methods)
			}
			if tc.decision == "decline" {
				if s.Snapshot().Connection == "ready" || s.Snapshot().Message == "" {
					t.Fatal("declined trust appeared ready", s.Snapshot())
				}
				oldID := s.Snapshot().Approvals[0].ID
				if err := s.Connect(t.Context()); err != nil {
					t.Fatal("explicit reconnect did not recheck trust", err)
				}
				pending := s.Snapshot().Approvals
				if len(pending) < 2 || pending[len(pending)-1].ID == oldID || pending[len(pending)-1].Status != "pending" {
					t.Fatal("new consent reused the declined approval identity", pending)
				}
			} else if s.Snapshot().Connection != "ready" {
				t.Fatal("trusted Bot did not become ready", s.Snapshot())
			}
		})
	}
}

func TestBotWorkspaceTrustPreservesConcurrentUntrustedDecision(t *testing.T) {
	s, observe := trustSessionFixture(t, "concurrent_untrusted")
	if err := s.Connect(t.Context()); err == nil {
		t.Fatal("stale trust write unexpectedly succeeded")
	}
	if err := s.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	writes, methods := observe()
	state := s.Snapshot()
	if writes != 1 || slices.Contains(methods, "thread/start") || state.Connection == "ready" || len(state.Approvals) != 1 || state.Approvals[0].Status != "pending" {
		t.Fatal("concurrent untrusted choice was not preserved", methods, state.Connection, state.Approvals)
	}
}

func TestBotWorkspaceTrustRequiresVersionBeforeWrite(t *testing.T) {
	s, observe := trustSessionFixture(t, "missing_version")
	if err := s.Connect(t.Context()); err == nil {
		t.Fatal("trust write without a native version unexpectedly succeeded")
	}
	_, methods := observe()
	if slices.Contains(methods, "config/batchWrite") || slices.Contains(methods, "thread/start") {
		t.Fatal("unversioned trust was dispatched or resident initialized", methods)
	}
}

func TestWorkspaceTrustIsLimitedToResidentNotebook(t *testing.T) {
	for _, owner := range []string{"ordinary", "worker", "mismatched"} {
		t.Run(owner, func(t *testing.T) {
			s, observe := trustSessionFixture(t, "")
			switch owner {
			case "ordinary":
				s.opts.BotTools = nil
			case "worker":
				s.workerOnly = true
			case "mismatched":
				s.opts.Directory = filepath.Dir(s.opts.Directory)
			}
			if err := s.Connect(t.Context()); (err != nil) != (owner == "mismatched") {
				t.Fatal(err)
			}
			_, methods := observe()
			if slices.Contains(methods, "config/read") || slices.Contains(methods, "config/batchWrite") {
				t.Fatal("Notebook trust ran for a different workspace or owner", methods)
			}
		})
	}
}

func TestBotWorkspacePolicyBlocksBeforeThread(t *testing.T) {
	s, observe := trustSessionFixture(t, "trusted_policy")
	if err := s.Connect(t.Context()); err == nil {
		t.Fatal("policy-disabled trusted project was accepted")
	}
	writes, methods := observe()
	if writes != 0 || s.Snapshot().Connection == "ready" || s.Snapshot().ConnectionIssue != "workspace_trust" || s.Snapshot().Message == "" {
		t.Fatal("policy block not shown", writes, s.Snapshot())
	}
	for _, method := range methods {
		if method == "thread/start" || method == "thread/resume" {
			t.Fatal("resident thread loaded disabled project config", methods)
		}
	}
}

func TestBotWorkspaceTrustKeepsNativeDetailsOutOfProductMessages(t *testing.T) {
	for _, mode := range []string{"write_policy", "trusted_policy", "read_failure"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := trustSessionFixture(t, mode)
			err := s.Connect(t.Context())
			state := s.Snapshot()
			if err == nil || state.ConnectionIssue != "workspace_trust" || !strings.Contains(state.Message, "信任") {
				t.Fatal("missing workspace trust guidance")
			}
			for _, private := range []string{"organization policy", "synthetic private", "app server error", "config/read", "-32603"} {
				if strings.Contains(state.Message, private) || strings.Contains(err.Error(), private) {
					t.Fatal("native diagnostic was copied into the user surface")
				}
			}
		})
	}
}

func TestUnknownBotTrustWriteIsNotReplayed(t *testing.T) {
	for _, initial := range []string{"write_unknown", "write_oversized", "unconfirmed_readback", "ancestor_readback"} {
		t.Run(initial, func(t *testing.T) { checkUnknownTrustWrite(t, initial) })
	}
}

func TestBotWorkspaceTrustRestartReconcilesOriginalDirectory(t *testing.T) {
	for _, tc := range []struct {
		name, initial string
		confirmed     bool
	}{
		{"absent", "", false},
		{"inherited", "enabled_ancestor", false},
		{"exact", "trusted", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before, observe := trustSessionFixture(t, tc.initial)
			// Simulate a process exit after saving intent with no observed reply.
			if err := os.WriteFile(before.opts.StateFile, raw(binding{Version: 1, TrustWriteUnknown: true}), 0600); err != nil {
				t.Fatal(err)
			}
			s := NewSession(before.opts)
			s.start = before.start
			defer s.Close(context.Background())
			err := s.Connect(t.Context())
			writes, methods := observe()
			if (err == nil) != tc.confirmed || writes != 0 || slices.Contains(methods, "thread/start") != tc.confirmed {
				t.Fatal("unexpected workspace trust reconciliation", err, methods)
			}
			var saved binding
			data, err := os.ReadFile(s.opts.StateFile)
			if err != nil || json.Unmarshal(data, &saved) != nil || saved.TrustWriteUnknown == tc.confirmed {
				t.Fatal("incorrect checkpoint after trust reconciliation", saved.TrustWriteUnknown, err)
			}
		})
	}
}

func checkUnknownTrustWrite(t *testing.T, initial string) {
	t.Helper()
	s, observe := trustSessionFixture(t, initial)
	if err := s.Connect(t.Context()); err == nil {
		t.Fatal("lost trust write response was accepted")
	} else if !strings.Contains(err.Error(), "不会重复写入") {
		t.Error("initial trust failure did not explain how to verify the original write", err)
	}
	if err := s.Connect(t.Context()); err == nil {
		t.Fatal("uncertain trust write was automatically retried")
	}
	writes, methods := observe()
	if writes != 1 || !strings.Contains(s.Snapshot().Message, "不会重复写入") {
		t.Fatal("uncertain trust write not fenced", writes, s.Snapshot().Message)
	}
	var saved binding
	data, err := os.ReadFile(s.opts.StateFile)
	if err != nil || json.Unmarshal(data, &saved) != nil || !saved.TrustWriteUnknown {
		t.Fatal("unknown trust receipt did not survive restart", err)
	}
	for _, method := range methods {
		if method == "thread/start" || method == "thread/resume" {
			t.Fatal("resident initialized with uncertain trust", methods)
		}
	}
}

func TestBotWorkspaceTrustRequiresDurableIntent(t *testing.T) {
	s, observe := trustSessionFixture(t, "")
	if err := os.Mkdir(s.opts.StateFile, 0700); err != nil {
		t.Fatal(err)
	}
	if err := s.Connect(t.Context()); err == nil {
		t.Fatal("unwritable trust checkpoint allowed connection")
	}
	if writes, methods := observe(); writes != 0 || slices.Contains(methods, "thread/start") {
		t.Fatal("mutation escaped a failed trust checkpoint", methods)
	}
	if err := os.Remove(s.opts.StateFile); err != nil {
		t.Fatal(err)
	}
	if err := s.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	var saved binding
	data, err := os.ReadFile(s.opts.StateFile)
	if writes, _ := observe(); writes != 1 || err != nil || json.Unmarshal(data, &saved) != nil || saved.TrustWriteUnknown {
		t.Fatal("confirmed trust did not settle the one durable intent", writes, err)
	}
}

func TestTrustedNotebookDoesNotRequireTrustingAncestorCheckout(t *testing.T) {
	s, inspect := trustSessionFixture(t, "trusted_with_disabled_ancestor")
	if err := s.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if s.Snapshot().Connection != "ready" {
		t.Fatal(s.Snapshot().Connection)
	}
	writes, methods := inspect()
	if writes != 0 {
		t.Fatal("ancestor trust was modified", writes)
	}
	found := false
	for _, method := range methods {
		if method == "thread/start" {
			found = true
		}
	}
	if !found {
		t.Fatal("trusted Notebook did not start", methods)
	}
}
