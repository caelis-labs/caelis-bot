package acp

import (
	"strings"
	"time"

	wire "github.com/caelis-labs/acp-go-sdk"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func (e *Engine) updateTool(s *session, t *turn, call wire.SessionToolCallUpdate) {
	if call.Content != nil {
		e.replaceToolContent(s, t, string(call.ToolCallId), call.Content)
	}
	if s.Task.ID != "" {
		e.updateWorkerTool(s, t, call)
	}
}

func (e *Engine) updateWorkerTool(s *session, t *turn, call wire.SessionToolCallUpdate) {
	var kind, status *string
	if call.Kind != nil {
		value := string(*call.Kind)
		kind = &value
	}
	if call.Status != nil {
		value := string(*call.Status)
		status = &value
	}
	if call.Locations != nil {
		path := ""
		if len(call.Locations) == 1 {
			path = call.Locations[0].Path
		}
		s.workerLocation(t.id+"/tool/"+string(call.ToolCallId), path)
	}
	e.workerTool(s, t, string(call.ToolCallId), call.Title, kind, status, workerToolContent(call.Content), call.Content != nil, false)
}

// Persist separately from public tool payloads so location hints never
// cross the peer wire. Sparse updates retain the original exact location.
func (s *session) workerLocation(id, path string) {
	if path == "" || len(path) > 4096 {
		delete(s.WorkerReadLocations, id)
		return
	}
	if s.WorkerReadLocations == nil {
		s.WorkerReadLocations = map[string]string{}
	}
	s.WorkerReadLocations[id] = path
}

// A call ID is unique within an ACP session. After the original turn has
// ended, a late update may change its known row but never start another call.
func lateWorkerToolTurn(s *session, active *turn, nativeID string) *turn {
	if s.Task.ID == "" || nativeID == "" {
		return nil
	}
	for i := len(s.Items) - 1; i >= 0; i-- {
		item := s.Items[i]
		if item.WorkerTool == nil || item.ID != item.TurnKey+"/tool/"+nativeID {
			continue
		}
		if active != nil && item.TurnKey == active.id {
			return nil
		}
		return &turn{id: item.TurnKey}
	}
	return nil
}

func (e *Engine) workerTool(s *session, t *turn, nativeID string, title, kind, status *string, data api.WorkerTool, replace, appendContent bool) {
	if nativeID == "" {
		return
	}
	id := t.id + "/tool/" + nativeID
	idx := -1
	for i := len(s.Items) - 1; i >= 0; i-- {
		if s.Items[i].ID == id {
			idx = i
			break
		}
	}
	row := api.Item{ID: id, TurnKey: t.id, Kind: "tool", SeenAt: time.Now().UnixMicro()}
	tool := api.WorkerTool{}
	if idx >= 0 {
		row = s.Items[idx]
		if row.WorkerTool != nil {
			tool = *row.WorkerTool
		}
	}
	if title != nil {
		tool.Title = api.BoundWorkerText(*title, 512)
	}
	if kind != nil {
		if *kind != "read" {
			delete(s.WorkerReadLocations, id)
		}
		tool.Kind = *kind
	}
	if status != nil {
		row.Status = *status
	} else if row.Status == "" {
		row.Status = "pending"
	}
	if replace {
		tool.Output, tool.Diffs = data.Output, data.Diffs
	} else if appendContent {
		if data.Output != "" {
			if tool.Output != "" {
				tool.Output += "\n"
			}
			tool.Output = api.BoundWorkerText(tool.Output+data.Output, 16<<10)
		}
		tool.Diffs = append(append([]api.WorkerDiff(nil), tool.Diffs...), data.Diffs[:min(len(data.Diffs), max(0, 4-len(tool.Diffs)))]...)
	}
	row.WorkerTool = &tool
	if s.active == t && (idx < 0 || row.Status != s.Items[idx].Status) {
		s.LastActivityAt = max(s.LastActivityAt, time.Now().UnixMilli())
	}
	if idx < 0 || s.Items[idx].WorkerTool == nil {
		t.assistantSegment++
	}
	if idx >= 0 {
		s.Items[idx] = row
	} else {
		s.Items = append(s.Items, row)
	}
}

func workerToolContent(content []wire.ToolCallContent) api.WorkerTool {
	tool := api.WorkerTool{}
	{
		tool.Diffs = nil
		var output strings.Builder
		for _, block := range content {
			if block.Content != nil && block.Content.Content.Text != nil && output.Len() < 16<<10 {
				if output.Len() > 0 {
					output.WriteByte('\n')
				}
				output.WriteString(api.BoundWorkerText(block.Content.Content.Text.Text, (16<<10)-output.Len()))
			}
			if diff := block.Diff; diff != nil && len(tool.Diffs) < 4 {
				var before *string
				if diff.OldText != nil {
					text := api.BoundWorkerText(*diff.OldText, 4<<10)
					before = &text
				}
				tool.Diffs = append(tool.Diffs, api.WorkerDiff{Path: api.BoundWorkerText(diff.Path, 1024), Before: before, After: api.BoundWorkerText(diff.NewText, 4<<10)})
			}
		}
		tool.Output = api.WorkerOutputText(output.String())
	}
	return tool
}

func (e *Engine) workerPlan(s *session, t *turn, entries []wire.PlanEntry) {
	plan := make([]api.WorkerPlanEntry, 0, min(len(entries), 32))
	for _, entry := range entries[:min(len(entries), 32)] {
		plan = append(plan, api.WorkerPlanEntry{Text: api.BoundWorkerText(entry.Content, 512), Status: string(entry.Status)})
	}
	id := t.id + "/plan"
	for i := len(s.Items) - 1; i >= 0 && s.Items[i].TurnKey == t.id; i-- {
		if s.Items[i].ID == id {
			s.Items[i].WorkerTool = &api.WorkerTool{Kind: "plan", Plan: plan}
			return
		}
	}
	if len(plan) != 0 {
		t.assistantSegment++
		s.Items = append(s.Items, api.Item{ID: id, TurnKey: t.id, Kind: "activity", WorkerTool: &api.WorkerTool{Kind: "plan", Plan: plan}})
	}
}
