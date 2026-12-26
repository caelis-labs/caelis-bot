package workerpeer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestIncompletePeerRegistryCannotReplaceIdentityOrBindings(t *testing.T) {
	for _, missing := range []string{"version", "identity", "grants", "bindings", "empty", "null", "grant-source", "grant-proof"} {
		t.Run(missing, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "peers.json")
			doc := map[string]any{
				"version":  2,
				"identity": "original-peer",
				"grants":   map[string]grant{"source": {Peer: "source", Hash: tokenHash("synthetic")}},
				"bindings": map[string]map[string]string{"source": {"job": "codex"}},
			}
			original, err := json.Marshal(doc)
			if err != nil {
				t.Fatal(err)
			}
			switch missing {
			case "null":
				doc = nil
			case "empty":
				clear(doc)
			case "grant-source":
				doc["grants"] = map[string]grant{"source": {Peer: "another", Hash: tokenHash("synthetic")}}
			case "grant-proof":
				doc["grants"] = map[string]grant{"source": {Peer: "source"}}
			default:
				delete(doc, missing)
			}
			damaged, err := json.Marshal(doc)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, damaged, 0600); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if s, err := Open(root, nil); !errors.Is(err, ErrRegistryInvalid) || s != nil {
					t.Error("accepted incomplete peer authority", err)
				}
				if current, err := os.ReadFile(path); err != nil || !bytes.Equal(damaged, current) {
					t.Error("overwrote damaged peer registry", err)
					break
				}
			}
			if err := os.WriteFile(path, original, 0600); err != nil {
				t.Fatal(err)
			}
			owner := newFixtureOwner()
			called := 0
			s, err := Open(root, func(ctx context.Context, source, runtime, root string) (Owner, string, *api.WorkExecutionSettings, error) {
				called++
				if source != "source" || runtime != "codex" || !OriginalBindingOnly(ctx) {
					t.Fatal("original route replaced by new defaults")
				}
				return owner, runtime, nil, nil
			})
			if err != nil || s.Status().Peer != "original-peer" || len(s.Status().Sources) != 1 {
				t.Fatal("original identity or grant lost", err)
			}
			defer s.Close(t.Context())
			ctx := context.WithValue(t.Context(), authenticatedGrantKey{}, authenticatedGrant{Peer: "source", Hash: tokenHash("synthetic")})
			if got, _, err := s.owner(ctx, "source", "job", "", false); err != nil || got != owner || called != 1 {
				t.Fatal("restored peer route unavailable", err)
			}
		})
	}
}

func TestRetainedPeerReceiptCannotStartAgainOnNewDefault(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "peers.json")
	first, other := newFixtureOwner(), newFixtureOwner()
	s, err := Open(root, func(context.Context, string, string, string) (Owner, string, *api.WorkExecutionSettings, error) {
		return first, "codex", nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	proof := authenticatedGrant{Peer: "source", Hash: tokenHash("synthetic")}
	s.state.Grants[proof.Peer] = grant{Peer: proof.Peer, Hash: proof.Hash}
	ctx := context.WithValue(t.Context(), authenticatedGrantKey{}, proof)
	start := api.WorkStart{TaskStart: api.TaskStart{RequestID: "original", Prompt: "synthetic"}, ID: "job", Workspace: t.TempDir()}
	request := Request{Action: "start", Start: start, startFingerprint: StartFingerprint(start)}
	if out := s.dispatch(ctx, proof.Peer, request); out.Error != "" || first.starts != 1 {
		t.Fatal("fixture did not dispatch the original request", out.Error)
	}
	if err := s.Close(ctx); err != nil {
		t.Fatal(err)
	}
	// A detached receipt still describes an attempted native call. Losing
	// only the binding must not turn that operation into a new preparation.
	delete(s.state.Bindings[proof.Peer], start.ID)
	damaged, err := json.Marshal(s.state)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, damaged, 0600); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(root, func(context.Context, string, string, string) (Owner, string, *api.WorkExecutionSettings, error) {
		return other, "caelis", nil, nil
	})
	if reopened != nil {
		defer reopened.Close(ctx)
		reopened.dispatch(ctx, proof.Peer, request)
	}
	if !errors.Is(err, ErrRegistryInvalid) || reopened != nil || first.starts != 1 || other.starts != 0 {
		t.Fatalf("retained request ran on another default: original=%d replacement=%d err=%v", first.starts, other.starts, err)
	}
	if current, err := os.ReadFile(path); err != nil || !bytes.Equal(damaged, current) {
		t.Fatal("replaced original receipt", err)
	}
}
