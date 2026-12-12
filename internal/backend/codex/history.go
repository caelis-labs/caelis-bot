package codex

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

const historyPageSize = 20

type turnPage struct {
	Data       []nativeTurn `json:"data"`
	NextCursor string       `json:"nextCursor"`
}

func unsupportedHistory(err error) bool {
	var native *NativeError
	return errors.As(err, &native) && (native.Code == -32601 || native.Code == -32602)
}

// Match the specific native lifecycle error, not every invalid-request error.
func nativeThreadError(err error, prefix, thread string) bool {
	var native *NativeError
	return thread != "" && errors.As(err, &native) && native.Code == -32600 && native.Message == prefix+thread
}
func cursorOrNil(cursor string) any {
	if cursor == "" {
		return nil
	}
	return cursor
}

// Reading older messages must not replay lifecycle, approvals, or child creation.
// A separate projector extracts only user/assistant content and result handles.
func (s *Session) LoadEarlier(context.Context) error { return nil }

// Only execution metadata and the latest human-message summary are observed.
// Bot never reloads tool history or uses a worker's payload size as admission.
func readThreadState(ctx context.Context, c *Client, id string) (nativeThread, error) {
	var response struct {
		Thread    nativeThread    `json:"thread"`
		ReadState json.RawMessage `json:"readState"`
	}
	if err := callDecode(ctx, c, "thread/read", map[string]any{"threadId": id, "includeTurns": false}, &response); err != nil {
		return nativeThread{}, err
	}
	if response.Thread.ID != id {
		return nativeThread{}, ErrProtocol
	}
	response.Thread.readState = response.ReadState
	// Compatibility peers may still include turns despite the explicit request.
	if len(response.Thread.Turns) > 1 {
		response.Thread.Turns = response.Thread.Turns[len(response.Thread.Turns)-1:]
	}
	var recent turnPage
	err := callDecode(ctx, c, "thread/turns/list", map[string]any{"threadId": id, "limit": 1, "sortDirection": "desc", "itemsView": "summary"}, &recent)
	if unsupportedHistory(err) {
		return response.Thread, nil
	}
	if err != nil {
		return response.Thread, err
	}
	if recent.Data == nil || len(recent.Data) > 1 {
		return response.Thread, ErrProtocol
	}
	if len(recent.Data) > 0 || len(response.Thread.Turns) == 0 {
		response.Thread.Turns = recent.Data
	}
	return response.Thread, nil
}

// A binding from before resident counting can have just the latest turn.
// Recover only terminal identities, never project items or restore execution
// from this optional read. Keep native admission independent of the scan.
func (s *Session) observeCompletionHistory(c *Client, epoch uint64, thread string) {
	ctx, cancel := s.operation(context.Background(), 3*time.Second)
	defer cancel()
	const pageSize = 100
	var found api.ResidentCompletions
	var cursor string
	for range 4 {
		s.mu.Lock()
		current := s.client == c && s.epoch == epoch && s.binding.ThreadID == thread &&
			!s.closed && !s.closing && s.binding.Completions.Count(thread) < api.RenewalTurnThreshold
		s.mu.Unlock()
		if !current {
			return
		}
		params := map[string]any{"threadId": thread, "itemsView": "notLoaded", "sortDirection": "desc", "limit": pageSize, "cursor": cursorOrNil(cursor)}
		raw, err := c.rpc.observe(ctx, "thread/turns/list", params)
		if err != nil {
			// Older peers can lack metadata-only paging. Do not request
			// full turns as a fallback. Retry transient errors on reconnect.
			if unsupportedHistory(err) {
				break
			}
			return
		}
		var page struct {
			Data       []struct{ ID, Status string }
			NextCursor string
		}
		if json.Unmarshal(raw, &page) != nil || page.Data == nil || len(page.Data) > pageSize {
			return
		}
		for _, turn := range page.Data {
			if turn.Status == "completed" {
				found.Record(thread, turn.ID)
			}
		}
		if found.Count(thread) >= api.RenewalTurnThreshold || page.NextCursor == "" || page.NextCursor == cursor || len(page.Data) == 0 {
			break
		}
		cursor = page.NextCursor
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client != c || s.epoch != epoch || s.binding.ThreadID != thread || s.closed || s.closing {
		return
	}
	// Merge with callbacks completed while the read was outstanding.
	for id := range found.Turns {
		s.binding.Completions.Record(thread, id)
	}
	s.binding.CompletionHistoryChecked = true
	if s.save() != nil {
		s.binding.CompletionHistoryChecked = false
		return
	}
	s.update()
}

func (s *Session) Revision() uint64 {
	if v := s.cached.Load(); v != nil {
		return v.Revision
	}
	return 0
}

// Native observers and pet polling do not need hydrated older messages.
func (s *Session) RecentSnapshot() api.Snapshot {
	var v api.Snapshot
	if cached := s.cached.Load(); cached != nil {
		v = *cached
	} else {
		v = s.Snapshot()
	}
	v.Items = api.RecentItems(v.Items, v.CurrentTurn)
	b, _ := json.Marshal(v)
	var out api.Snapshot
	_ = json.Unmarshal(b, &out)
	out.RuntimeOwner = v.RuntimeOwner
	out.InputSources = append([]api.InputSource(nil), v.InputSources...)
	out.ChatOwner = v.ChatOwner
	out.LastReceipt.ChatOwner = v.LastReceipt.ChatOwner
	out.ScheduledSources = append([]api.ScheduledSource(nil), v.ScheduledSources...)
	out.ReportSources = append([]api.ReportSource(nil), v.ReportSources...)
	return out
}

// ComposerSnapshot never traverses or serializes the transcript. Only interaction
// authority and value-only reference metadata cross the quick-input boundary.
func (s *Session) ComposerSnapshot() api.Snapshot {
	if s.mu.TryLock() {
		v := s.composerLocked()
		s.cachedComposer.Store(&v)
		s.mu.Unlock()
	}
	if v := s.cachedComposer.Load(); v != nil {
		b, _ := json.Marshal(v)
		var out api.Snapshot
		_ = json.Unmarshal(b, &out)
		return out
	}
	return api.Snapshot{Connection: "offline", Items: []api.Item{}, Approvals: []api.Approval{}}
}
func (s *Session) composerLocked() api.Snapshot {
	v := s.state
	v.Items = []api.Item{}
	v.Reviews = []api.Review{}
	v.References = append([]api.Reference{}, v.References...)
	approvals := v.Approvals
	v.Approvals = []api.Approval{}
	for _, a := range approvals {
		if a.Status != "resolved" {
			v.Approvals = append(v.Approvals, api.Approval{Status: a.Status})
		}
	}
	return v
}
