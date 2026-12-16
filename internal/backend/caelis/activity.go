package caelis

import (
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

func applyToolActivity(v *view, e wire.Envelope) {
	var call wire.ACPToolCallUpdate
	if json.Unmarshal(value(e.Update), &call) != nil || call.ToolCallId == "" || (call.SessionUpdate != "tool_call" && call.SessionUpdate != "tool_call_update") {
		return
	}
	id := value(e.TurnId) + "/activity/" + call.ToolCallId
	final := value(e.Final) || value(call.Status) == "completed" || value(call.Status) == "failed"
	if e.ParentTool != nil {
		if !final || value(e.ParentTool.ToolCallId) != call.ToolCallId {
			return
		}
		// Terminal task frames can use a different turn identity. Only close
		// an existing invocation; never create work from child observations.
		for i := len(v.Items) - 1; i >= 0; i-- {
			item := &v.Items[i]
			if item.Kind == "activity" && strings.HasSuffix(item.ID, "/activity/"+call.ToolCallId) && item.Status == "inProgress" {
				item.Status = "completed"
				if v.WorkerOutput != nil {
					projectWorkerTool(item, call, v.State.Controller.Kind)
					if value(call.Status) == "failed" {
						item.Status = "failed"
					}
				}
				return
			}
		}
		return
	}
	index := -1
	for i := range v.Items {
		if v.Items[i].ID == id {
			index = i
			break
		}
	}
	if index < 0 {
		if call.SessionUpdate != "tool_call" && !final && v.WorkerOutput == nil {
			return
		}
		v.Items = append(v.Items, api.Item{ID: id, TurnKey: value(e.TurnId), Kind: "activity", Status: "inProgress"})
		index = len(v.Items) - 1
	}
	item := &v.Items[index]
	settled := item.Status == "completed" || item.Status == "failed"
	if settled && v.WorkerOutput == nil {
		return
	}
	if call.Kind != nil || call.Name != nil || call.Locations != nil || item.Activity == nil {
		a := &api.Activity{Kind: "tool", Target: value(call.Name)}
		if item.Activity != nil {
			*a = *item.Activity
		}
		if a.Kind == "tool" && call.Name != nil {
			a.Target = value(call.Name)
		}
		switch value(call.Kind) {
		case "read", "edit", "search", "fetch", "execute":
			if a.Kind != value(call.Kind) {
				a.Target = ""
			}
			a.Kind = value(call.Kind)
		case "delete", "move":
			a.Kind = "edit"
			a.Target = ""
		case "think":
			a.Kind = "plan"
			a.Target = ""
		}
		switch value(call.Name) {
		case "WebSearch":
			a.Kind, a.Target = "web", ""
		case "WebFetch":
			a.Kind, a.Target = "fetch", ""
		case "Spawn", "WaitThread":
			a.Kind, a.Target = "delegate", ""
		}
		if (a.Kind == "read" || a.Kind == "edit") && call.Locations != nil {
			a.Target = ""
			if len(call.Locations) == 1 {
				a.Target = filepath.Base(call.Locations[0].Path)
			}
		}
		item.Activity = a
	}
	if v.WorkerOutput != nil {
		projectWorkerTool(item, call, v.State.Controller.Kind)
	}
	if final && !settled {
		item.Status = "completed"
	}
	if value(call.Status) == "failed" {
		item.Status = "failed"
	}
}

func projectWorkerTool(item *api.Item, call wire.ACPToolCallUpdate, controller wire.ControllerKind) {
	tool := api.WorkerTool{}
	if item.WorkerTool != nil {
		tool = *item.WorkerTool
	}
	tool.Caelis = workerToolDisplay(controller, call, tool.Caelis)
	if call.Locations != nil {
		item.WorkerReadLocation = ""
		if len(call.Locations) == 1 && len(call.Locations[0].Path) <= 4096 {
			item.WorkerReadLocation = call.Locations[0].Path
		}
	}
	if call.Kind != nil {
		tool.Kind = *call.Kind
		if tool.Kind != "read" {
			item.WorkerReadLocation = ""
		}
	}
	if call.Title != nil {
		tool.Title = api.BoundWorkerText(*call.Title, 512)
	}
	if call.Content != nil {
		tool.Output, tool.Diffs = "", nil
		for _, block := range call.Content {
			switch block.Type {
			case "content", "terminal":
				encoded, err := json.Marshal(block.Content)
				var content struct{ Type, Text string }
				if err == nil && json.Unmarshal(encoded, &content) == nil && content.Type == "text" && len(tool.Output) < 16<<10 {
					if tool.Output != "" {
						tool.Output += "\n"
					}
					tool.Output = api.BoundWorkerText(tool.Output+api.WorkerOutputText(content.Text), 16<<10)
				}
			case "diff":
				if block.Path != nil && len(tool.Diffs) < 4 {
					entry := api.WorkerDiff{Path: api.BoundWorkerText(*block.Path, 1024), After: api.BoundWorkerText(value(block.NewText), 4<<10)}
					if block.OldText != nil {
						old := api.BoundWorkerText(*block.OldText, 4<<10)
						entry.Before = &old
					}
					tool.Diffs = append(tool.Diffs, entry)
				}
				for i, change := range block.Changes {
					if len(tool.Diffs) >= 4 {
						break
					}
					entry := api.WorkerDiff{Path: api.BoundWorkerText(change.Path, 1024)}
					if i == 0 && block.Patch != nil {
						entry.Patch = api.BoundWorkerText(block.Patch.Text, 12<<10)
					}
					tool.Diffs = append(tool.Diffs, entry)
				}
			}
		}
	}
	item.WorkerTool = &tool
}
