// Package replyroute owns the resident Bot's push destination per native conversation.
package replyroute

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

// Endpoint identifies a trusted ingress. Binding identifies one pairing lifetime.
type Endpoint struct {
	Channel string `json:"channel"`
	Binding string `json:"binding,omitempty"`
}

type sourceKey struct{}

func WithSource(ctx context.Context, endpoint Endpoint) context.Context {
	return context.WithValue(ctx, sourceKey{}, endpoint)
}

func FromLocal(ctx context.Context) context.Context {
	return WithSource(ctx, Endpoint{Channel: "local"})
}

// Token binds deferred sends to one destination generation. Since is the
// earliest eligible publication (the original admission's Unix microseconds).
type Token struct {
	Session    string   `json:"session"`
	Endpoint   Endpoint `json:"endpoint"`
	Generation uint64   `json:"generation"`
	Since      int64    `json:"since"`
}

func (t Token) Includes(seenAt int64) bool { return seenAt > t.Since }

func Session(v api.Snapshot) string {
	if v.ChatOwner != "" {
		return v.ChatOwner
	}
	return v.RuntimeOwner
}

type input struct {
	Session  string   `json:"session"`
	Endpoint Endpoint `json:"endpoint"`
	At       int64    `json:"at"`
	Order    uint64   `json:"order"`
	Accepted bool     `json:"accepted,omitempty"`
}

type destination struct {
	Token
	Request string `json:"request"`
	Order   uint64 `json:"order"`
}

type document struct {
	Order  uint64                 `json:"order"`
	Inputs map[string]input       `json:"inputs"`
	Routes map[string]destination `json:"routes"`
}

type Store struct {
	mu      sync.Mutex
	path    string
	state   document
	dirty   bool
	loadErr error
	pending map[string]input
}

func Open(root string) (*Store, error) {
	s := &Store{pending: map[string]input{}, path: filepath.Join(root, "reply-destinations.json"), state: document{
		Inputs: map[string]input{}, Routes: map[string]destination{},
	}}
	body, err := localstate.ReadAfterWrites(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		s.loadErr = err
		return s, err
	}
	if err := json.Unmarshal(body, &s.state); err != nil || s.state.Inputs == nil || s.state.Routes == nil {
		s.loadErr = errors.New("resident reply destinations are unavailable")
		return s, s.loadErr
	}
	for id, in := range s.state.Inputs {
		if !in.Accepted {
			s.pending[id] = in
		}
	}
	return s, nil
}

type engine interface {
	Snapshot() api.Snapshot
	Submit(context.Context, api.Submission, []api.InputFile) (api.Receipt, error)
}

// Submit runs inside resident user admission, after any foreground conversation
// renewal. Save the source before native dispatch, then only promote a matching
// receipt. Unknown dispatches are reconciled from native evidence, without replay.
func (s *Store) Submit(ctx context.Context, target engine, in api.Submission, files []api.InputFile) (api.Receipt, error) {
	endpoint, ok := ctx.Value(sourceKey{}).(Endpoint)
	if s == nil || !ok || in.ID == "" || in.HostNotice || in.Scheduled || in.Dream || in.SystemSource != "" {
		return target.Submit(ctx, in, files)
	}
	owner := Session(target.Snapshot())
	if owner == "" || s.loadErr != nil {
		return target.Submit(ctx, in, files)
	}
	original, err := s.begin(owner, in.ID, endpoint)
	if err != nil {
		return api.Receipt{ID: in.ID, Outcome: "rejected", Message: "消息来源暂无法保存，请稍后重试"}, err
	}
	if original.Outcome != "" {
		return original, nil
	}
	receipt, submitErr := target.Submit(ctx, in, files)
	outcome := ""
	if receipt.ID == in.ID && Session(target.Snapshot()) == owner {
		outcome = receipt.Outcome
	} else if errors.Is(submitErr, api.ErrRecoveryPending) {
		outcome = "rejected"
	}
	s.mu.Lock()
	if s.settle(in.ID, outcome) {
		_ = s.save()
	}
	s.mu.Unlock()
	return receipt, submitErr
}

func (s *Store) begin(owner, id string, endpoint Endpoint) (api.Receipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.state.Inputs[id]; ok {
		outcome := "unknown"
		if existing.Endpoint != endpoint || existing.Session != owner {
			outcome = "rejected"
		} else if existing.Accepted {
			outcome = "accepted"
		}
		return api.Receipt{ID: id, Outcome: outcome}, nil
	}
	s.state.Order++
	s.state.Inputs[id] = input{Session: owner, Endpoint: endpoint, Order: s.state.Order, At: time.Now().UnixMicro()}
	if err := s.save(); err != nil {
		delete(s.state.Inputs, id)
		s.dirty = true
		return api.Receipt{}, err
	}
	s.pending[id] = s.state.Inputs[id]
	return api.Receipt{}, nil
}

// Observe settles only a recorded input on its original conversation using
// private native facts. Shared transcript rows and command feedback are excluded.
func (s *Store) Observe(v api.Snapshot) {
	if s == nil || s.loadErr != nil || Session(v) == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	session := Session(v)
	if p := s.pending[v.LastReceipt.ID]; p.Session == session {
		s.settle(v.LastReceipt.ID, v.LastReceipt.Outcome)
	}
	for _, source := range v.InputSources {
		if source.RuntimeOwner == v.RuntimeOwner && source.TurnKey != "" && s.pending[source.RequestID].Session == session {
			s.settle(source.RequestID, "accepted")
		}
	}
	if s.dirty {
		_ = s.save()
	}
}

func (s *Store) settle(id, outcome string) bool {
	p, ok := s.pending[id]
	if !ok {
		return false
	}
	switch outcome {
	case "rejected":
		delete(s.state.Inputs, id)
	case "accepted":
		p.Accepted = true
		s.state.Inputs[id] = p
		current := s.state.Routes[p.Session]
		if p.Order > current.Order {
			if p.Endpoint != current.Endpoint {
				current.Token = Token{Session: p.Session, Endpoint: p.Endpoint, Generation: p.Order, Since: p.At}
			}
			current.Request, current.Order = id, p.Order
			s.state.Routes[p.Session] = current
		}
	default:
		return false
	}
	delete(s.pending, id)
	s.dirty = true
	return true
}

func (s *Store) save() error {
	err := localstate.WriteAdmission(s.path, s.state)
	s.dirty = err != nil
	return err
}

// Current returns a remotely deliverable generation. A newer unresolved
// cross-endpoint input freezes pushes until its original result is known.
func (s *Store) Current(session string, endpoint Endpoint) (Token, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current := s.state.Routes[session]
	if s.loadErr != nil || s.dirty || current.Endpoint != endpoint || current.Generation == 0 {
		return Token{}, false
	}
	for _, p := range s.pending {
		if p.Session == session && p.Order > current.Order && p.Endpoint != endpoint {
			return Token{}, false
		}
	}
	return current.Token, true
}

func (s *Store) Matches(token Token) bool {
	current, ok := s.Current(token.Session, token.Endpoint)
	return ok && current == token
}

// Obsolete distinguishes an ended generation from a temporarily fenced one.
func (s *Store) Obsolete(token Token) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadErr != nil || !s.dirty && s.state.Routes[token.Session].Token != token
}

// IsInput ties a technical status to the prompt that currently owns delivery.
func (s *Store) IsInput(token Token, id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	current := s.state.Routes[token.Session]
	return current.Token == token && current.Request == id
}
