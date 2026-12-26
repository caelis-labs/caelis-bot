// Package replyroute owns the resident Bot's push destination per native conversation.
package replyroute

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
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

func (e Endpoint) pairedChannel() bool {
	return e.Binding != "" && (e.Channel == "telegram" || e.Channel == "weixin")
}

// HasChannelSource identifies a native inbox that can retain the original
// input after a pre-dispatch refusal. Never infer it from a request ID.
func HasChannelSource(ctx context.Context) bool {
	endpoint, _ := ctx.Value(sourceKey{}).(Endpoint)
	return endpoint.pairedChannel()
}

// Token binds deferred sends to one destination generation. Since is the
// earliest eligible publication (the original admission's Unix microseconds).
type Token struct {
	Session    string   `json:"session"`
	Endpoint   Endpoint `json:"endpoint"`
	Generation uint64   `json:"generation"`
	Since      int64    `json:"since"`
}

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
	Before   []string `json:"before,omitempty"`
	Captured bool     `json:"captured,omitempty"`
}

type destination struct {
	Token
	Request  string            `json:"request"`
	Order    uint64            `json:"order"`
	Before   []string          `json:"before,omitempty"`
	Captured bool              `json:"captured,omitempty"`
	Streams  map[string]string `json:"streams,omitempty"` // native item ID -> original turn at explicit handoff
}

type document struct {
	Order    uint64                 `json:"order"`
	Archived bool                   `json:"archived,omitempty"`
	Inputs   map[string]input       `json:"inputs"`
	Routes   map[string]destination `json:"routes"`
}

type Store struct {
	mu      sync.Mutex
	path    string
	state   document
	dirty   bool
	loadErr error
	pending map[string]input
	active  map[string]bool
	now     func() time.Time
}

func Open(root string) (*Store, error) {
	s := &Store{pending: map[string]input{}, active: map[string]bool{}, now: time.Now,
		path: filepath.Join(root, "reply-destinations.json")}
	s.loadErr = s.load()
	return s, s.loadErr
}

// Load into a separate document. A failed read cannot replace a known route.
func (s *Store) load() error {
	var state document
	body, err := localstate.ReadAfterWrites(s.path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		state = document{Inputs: map[string]input{}, Routes: map[string]destination{}}
	case err != nil:
		return err
	case json.Unmarshal(body, &state) != nil || state.Inputs == nil || state.Routes == nil:
		return errors.New("resident reply destinations are unavailable")
	}
	pending := make(map[string]input)
	for id, in := range state.Inputs {
		if !in.Accepted {
			pending[id] = in
		}
	}
	s.state, s.pending = state, pending
	return nil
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
	if s == nil || !ok || in.ID == "" || in.HostNotice || in.Scheduled || in.SystemSource != "" {
		return target.Submit(ctx, in, files)
	}
	if err := ctx.Err(); err != nil {
		return api.Receipt{ID: in.ID, Outcome: "rejected", Deferred: true}, err
	}
	at := s.now().UnixMicro()
	var owner, runtimeOwner string
	var preexisting []string
	api.InspectInput(target, func(before api.Snapshot) {
		owner, runtimeOwner = Session(before), before.RuntimeOwner
		preexisting = publicationBoundary(before, owner, at)
	})
	if in.SystemOwner != "" && in.SystemOwner != owner && in.SystemOwner != runtimeOwner {
		return api.Receipt{ID: in.ID, Outcome: "rejected", Deferred: true}, api.ErrRecoveryPending
	}
	original, err := s.beginInput(ctx, in.ID, input{Session: owner, Endpoint: endpoint, At: at, Before: preexisting, Captured: true}, true)
	if err != nil {
		return api.Receipt{ID: in.ID, Outcome: "rejected", Message: "消息来源暂无法保存，请稍后重试"}, err
	}
	if original.Outcome != "" {
		// A bound question or quote cannot be redirected to a different owner.
		if in.SystemOwner != "" && original.ChatOwner != owner {
			original = api.Receipt{ID: in.ID, Outcome: "rejected"}
		}
		original.Replayed = true
		return original, nil
	}
	receipt := api.Receipt{ID: in.ID, Outcome: "rejected", Deferred: true}
	submitErr := ctx.Err()
	if submitErr == nil {
		receipt, submitErr = target.Submit(ctx, in, files)
	}
	api.InspectInput(target, func(after api.Snapshot) {
		receipt = s.finishInput(after, in.ID, owner, receipt, submitErr)
	})
	return receipt, submitErr
}

func (s *Store) finishInput(after api.Snapshot, id, owner string, receipt api.Receipt, submitErr error) api.Receipt {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.active, id)
	// A definite refusal settles this invocation even if the active session
	// changed. Empty/mismatched identity is otherwise never evidence of dispatch.
	refused := errors.Is(submitErr, api.ErrRecoveryPending) && receipt.Outcome != "unknown" && receipt.Outcome != "accepted" ||
		receipt.Outcome == "rejected" && (receipt.ID == id || receipt.ID == "")
	if refused {
		s.settle(id, "rejected")
		receipt.ID, receipt.Outcome = id, "rejected"
	} else if receipt.ID == id {
		receiptOwner := receipt.ChatOwner
		if receiptOwner == "" && owner != "" && Session(after) == owner {
			receiptOwner = owner // stable binding for adapters without an explicit receipt owner
		}
		if receiptOwner != "" && s.bind(id, receiptOwner) {
			s.settle(id, receipt.Outcome)
		}
	}
	if !refused {
		s.observeLocked(after)
		if p, ok := s.state.Inputs[id]; ok && p.Accepted {
			receipt.ID, receipt.Outcome, receipt.ChatOwner = id, "accepted", p.Session
			receipt.Pending = false
		} else if p, ok := s.pending[id]; ok {
			pending := after.LastReceipt.ID == id && after.LastReceipt.Outcome == "unknown" && after.LastReceipt.Pending && Session(after) == p.Session
			receipt = api.Receipt{ID: id, Outcome: "unknown", ChatOwner: p.Session, Pending: pending}
		} else {
			receipt.ID, receipt.Outcome = id, "rejected"
			receipt.Pending = false
		}
	}
	if s.dirty {
		_ = s.save()
	}
	return receipt
}

// The native snapshot captures already visible outputs whose timestamp alone
// cannot place them before admission, including undated rows first seen by IM.
func publicationBoundary(v api.Snapshot, owner string, at int64) []string {
	var ids []string
	for _, item := range v.Items {
		if item.ID == "" || item.ChatOwner != "" && item.ChatOwner != owner || item.SeenAt != 0 && item.SeenAt < at {
			continue
		}
		if item.Kind == "assistant" || item.Kind == "tool" {
			ids = append(ids, api.NativeChatID(owner, item.ID))
		}
	}
	for _, approval := range v.Approvals {
		if approval.SeenAt >= at {
			ids = append(ids, "approval:"+approval.ID)
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

func (s *Store) beginInput(ctx context.Context, id string, next input, active bool) (api.Receipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loadErr != nil {
		s.loadErr = s.load()
		if s.loadErr != nil {
			return api.Receipt{}, s.loadErr
		}
	}
	if existing, ok := s.state.Inputs[id]; ok {
		// A retry reads the original admission. A later resident selection
		// cannot change its outcome, destination or pairing lifetime.
		if existing.Endpoint != next.Endpoint {
			return api.Receipt{ID: id, Outcome: "rejected"}, nil
		}
		outcome := "unknown"
		if existing.Accepted {
			outcome = "accepted"
		}
		return api.Receipt{ID: id, Outcome: outcome, ChatOwner: existing.Session}, nil
	}
	if s.state.Archived {
		if receipt, err := s.archivedReceipt(id, next); receipt.ID != "" || err != nil {
			return receipt, err
		}
	}
	s.state.Order++
	next.Order = s.state.Order
	s.state.Inputs[id] = next
	if err := s.saveInput(localstate.SubmissionWriter(ctx)); err != nil {
		delete(s.state.Inputs, id)
		s.dirty = true
		localstate.ReconcileUnsent(err, &s.mu, func() {
			if s.dirty && s.loadErr == nil {
				_ = s.save()
			}
		})
		return api.Receipt{}, err
	}
	s.pending[id] = next
	if active {
		s.active[id] = true
	}
	return api.Receipt{}, nil
}

// Observe settles only original native request evidence. Shared transcript
// rows carry no receipt authority. In-flight calls settle their own result.
func (s *Store) Observe(v api.Snapshot) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loadErr != nil {
		s.loadErr = s.load()
		if s.loadErr != nil {
			return
		}
	}
	s.observeLocked(v)
	if s.dirty {
		_ = s.save()
	}
}

func (s *Store) observeLocked(v api.Snapshot) {
	receipt := v.LastReceipt
	if receipt.ChatOwner != "" && s.bind(receipt.ID, receipt.ChatOwner) {
		s.settle(receipt.ID, receipt.Outcome)
	}
	for _, source := range v.InputSources {
		if len(s.pending) == 0 {
			return
		}
		owner := source.ChatOwner
		if owner == "" && source.RuntimeOwner != "" && source.RuntimeOwner == v.RuntimeOwner {
			if p := s.pending[source.RequestID]; p.Session == Session(v) {
				owner = p.Session
			}
		}
		if owner != "" && source.TurnKey != "" && s.bind(source.RequestID, owner) {
			s.settle(source.RequestID, "accepted")
		}
	}
}

func (s *Store) bind(id, owner string) bool {
	p, ok := s.pending[id]
	if !ok || s.active[id] || p.Session != "" && p.Session != owner {
		return false
	}
	if p.Session == "" {
		p.Session = owner
		s.pending[id], s.state.Inputs[id] = p, p
		s.dirty = true
	}
	return true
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
		if p.Session == "" {
			return false
		}
		p.Accepted = true
		current := s.state.Routes[p.Session]
		if p.Order > current.Order {
			if p.Endpoint != current.Endpoint {
				current = destination{
					Token:  Token{Session: p.Session, Endpoint: p.Endpoint, Generation: p.Order, Since: p.At},
					Before: p.Before, Captured: p.Captured,
				}
			}
			current.Request, current.Order = id, p.Order
			s.state.Routes[p.Session] = current
		}
		p.Before = nil
		s.state.Inputs[id] = p
	default:
		return false
	}
	delete(s.pending, id)
	s.dirty = true
	return true
}

func (s *Store) save() error { return s.saveInput(localstate.WriteAdmission) }

func (s *Store) saveInput(write func(string, any) error) error {
	err := s.compactAccepted()
	if err == nil {
		err = write(s.path, s.state)
	}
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
		if (p.Session == "" || p.Session == session) && p.Order > current.Order && p.Endpoint != endpoint {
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
	return s.loadErr == nil && !s.dirty && s.state.Routes[token.Session].Generation > token.Generation
}

// Includes checks publication identity at the admission boundary. Legacy
// generations keep their strict timestamp rule until the next takeover.
func (s *Store) Includes(token Token, id string, seenAt int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	route := s.state.Routes[token.Session]
	return route.Token == token && route.includes(id, seenAt)
}

// ItemPublication keeps the original IM cursor intact. A live stream observed
// at handoff publishes its final version no earlier than that handoff. Its
// interim deltas cannot become messages on the new destination.
func (s *Store) ItemPublication(token Token, item api.Item) (int64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	route := s.state.Routes[token.Session]
	if route.Token != token || item.ChatOwner != token.Session || item.ChatHistoryOnly {
		return 0, false
	}
	if turn, ok := route.Streams[api.NativeChatID(token.Session, item.ID)]; ok {
		return token.Since, item.Kind == "assistant" && item.TurnKey == turn && item.Status == "completed"
	}
	return item.SeenAt, route.includes(item.ID, item.SeenAt)
}

func (route destination) includes(id string, seenAt int64) bool {
	if seenAt == 0 || seenAt < route.Since {
		return false
	}
	if !route.Captured || id == "" {
		return seenAt > route.Since
	}
	_, before := slices.BinarySearch(route.Before, api.NativeChatID(route.Session, id))
	return !before
}

// IsInput ties a technical status to the prompt that currently owns delivery.
func (s *Store) IsInput(token Token, id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	current := s.state.Routes[token.Session]
	return current.Token == token && current.Request == id
}

// Refresh is an authenticated host command, never a native submission. Serialize
// it with prompt admission, so an older, late receipt cannot undo the handoff.
// Keep the same generation on continuation (including Weixin's unsent parts).
func (s *Store) Refresh(v api.Snapshot, endpoint Endpoint, command string) bool {
	owner := Session(v)
	if s == nil || owner == "" || command == "" || !endpoint.pairedChannel() {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loadErr != nil || s.dirty {
		return false
	}
	id := "refresh:" + command
	next := input{Session: owner, Endpoint: endpoint, Accepted: true, At: s.now().UnixMicro()}
	if _, exists := s.state.Inputs[id]; exists {
		return false
	}
	if s.state.Archived {
		if receipt, err := s.archivedReceipt(id, next); err != nil || receipt.ID != "" {
			return false
		}
	}
	s.state.Order++
	next.Order = s.state.Order
	s.state.Inputs[id] = next
	current := s.state.Routes[owner]
	if current.Endpoint != endpoint {
		current = destination{
			Token:  Token{Session: owner, Endpoint: endpoint, Generation: next.Order, Since: next.At},
			Before: publicationBoundary(v, owner, next.At), Captured: true,
		}
		for _, item := range v.Items {
			if item.ChatOwner != owner || item.ChatHistoryOnly || item.ID == "" || item.TurnKey == "" || item.TurnKey != v.CurrentTurn ||
				item.Kind != "assistant" || item.Status != "inProgress" {
				continue
			}
			if current.Streams == nil {
				current.Streams = make(map[string]string)
			}
			current.Streams[api.NativeChatID(owner, item.ID)] = item.TurnKey
		}
	}
	current.Order = next.Order
	s.state.Routes[owner] = current
	if s.save() != nil {
		// A failed checkpoint must not be promoted by a later Observe.
		s.loadErr = s.load()
		return false
	}
	return true
}
