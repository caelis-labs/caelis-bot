package caelis

import (
	"encoding/json"
	"slices"
	"sort"

	"github.com/caelis-labs/caelis-bot/internal/backend/activation"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

// Background turns are correlated through native command targets. Safe-point
// input IDs additionally classify inputs; prose never establishes provenance.
func (s *Session) applyScheduledEnvelope(v *view, e wire.Envelope, scope inputScope) {
	if v.WorkerOutput == nil && scope.SessionID != "" {
		for _, worker := range s.state.Workers {
			if worker.Binding.SessionId == scope.SessionID {
				v.WorkerOutput = newWorkerTranscript(scope.SessionID, v.Items)
				break
			}
		}
	}
	turn := value(e.TurnId)
	id := value(e.InputOperationId)
	j := s.state.Operations[id]
	scheduled := turn != "" && j.Scheduled
	hostNotice := j.hostNotice()
	if !hostNotice && id == "" && turn != "" {
		for _, candidate := range s.state.Operations {
			if candidate.TurnID == turn && candidate.hostNotice() {
				hostNotice = true
				break
			}
		}
	}
	if scheduled {
		j.TurnID = turn
		s.state.Operations[id] = j
	}
	if v.WorkerOutput != nil && v.WorkerOutput.Session == scope.SessionID && workerActivityEnvelope(v, e, scope.SessionID) {
		v.LastActivityAt = max(v.LastActivityAt, e.OccurredAt.UnixMilli())
	}
	applyScopedEnvelope(v, e, scope, scheduled, hostNotice)
	if v.WorkerOutput != nil && v.WorkerOutput.Session == scope.SessionID {
		v.WorkerOutput.observeItems(v.Items)
	}
	if turn != "" && e.Lifecycle != nil && e.Kind == "caelis/lifecycle" && value(e.ApprovalRequestId) == "" && (value(e.Scope) == "" || value(e.Scope) == "main") {
		if v.Turns == nil {
			v.Turns = map[string]string{}
		}
		v.Turns[turn] = e.Lifecycle.State
	}
}

// Only canonical activity carries a durable occurrence time. Snapshots,
// mirrors, transient streaming, and history reads cannot manufacture one.
func workerActivityEnvelope(v *view, e wire.Envelope, sid string) bool {
	turn := value(e.TurnId)
	if e.Delivery.Mode != wire.DeliveryModeCanonical || e.OccurredAt == nil || e.OccurredAt.IsZero() ||
		turn == "" || retiredRunHead(v, turn) || e.ParentTool != nil ||
		(e.SessionId != nil && *e.SessionId != sid) || (value(e.Scope) != "" && value(e.Scope) != "main") {
		return false
	}
	if e.Kind == "caelis/lifecycle" && e.Lifecycle != nil {
		switch e.Lifecycle.State {
		case "started", "running", "completed", "failed", "cancelled", "interrupted", "stopped":
			return true
		}
	}
	if e.Kind != "session/update" {
		return false
	}
	var update struct {
		Kind string `json:"sessionUpdate"`
	}
	if json.Unmarshal(value(e.Update), &update) != nil {
		return false
	}
	switch update.Kind {
	case "user_message_chunk", "agent_message_chunk", "tool_call", "tool_call_update":
		return true
	default:
		return false
	}
}

func (s *Session) presentScheduled(out api.Snapshot, v *view) api.Snapshot {
	turns := map[string]string{}
	dreams := map[string]string{}
	notices := map[string]bool{}
	path := "/sessions/" + idPath(s.state.Session.SessionId)
	for id, j := range s.state.Operations {
		if j.hostNotice() {
			notices[id] = true
			if (j.SystemSource == "" || j.SystemSource == api.SystemWorkerResult) && out.RuntimeOwner != "" && j.TurnID != "" && succeeded(wire.Outcome(j.Outcome)) && (j.Path == path+"/prompt" || j.Path == path+"/steer") {
				phase := v.Turns[j.TurnID]
				if phase == "cancelled" {
					phase = "interrupted"
				}
				out.ReportSources = append(out.ReportSources, api.ReportSource{RuntimeOwner: out.RuntimeOwner, TurnKey: j.TurnID, ReportID: id, Phase: phase})
			}
		}
		if j.Scheduled && j.TurnID != "" {
			status := ""
			for sid, history := range s.state.Views {
				if j.Path == "/sessions/"+idPath(sid)+"/prompt" {
					status = history.Turns[j.TurnID]
				}
			}
			if j.TurnID == out.CurrentTurn {
				status = value(v.State.Run.Status)
			}
			turns[j.TurnID] = status
			if status == "cancelled" {
				status = "interrupted"
			}
			if !j.Dream && succeeded(wire.Outcome(j.Outcome)) {
				for _, request := range j.OriginRequests {
					out.ScheduledSources = append(out.ScheduledSources, api.ScheduledSource{RuntimeOwner: j.OriginOwner, TurnKey: j.TurnID, RequestID: request, Phase: status})
				}
			}
			if j.Dream {
				dreams[j.TurnID] = status
			}
		}
	}
	if len(notices) != 0 {
		// A scheduled notice may be rendered over an immutable publication.
		out.Items = slices.Clone(out.Items)
		for index := range out.Items {
			item := &out.Items[index]
			if item.Kind == "user" && notices[item.RequestID] {
				item.Kind = "hostNotice"
			}
		}
	}
	sort.Slice(out.ReportSources, func(i, j int) bool { return out.ReportSources[i].ReportID < out.ReportSources[j].ReportID })
	pending := s.sendingScheduled != ""
	if pending && out.CurrentTurn != s.scheduledPreviousTurn {
		turns[out.CurrentTurn] = "running"
	}
	return activation.Dream(activation.Present(out, turns, pending), dreams, pending && s.state.Operations[s.sendingScheduled].Dream)
}
