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
		activityKind := ""
		if item.Activity != nil {
			activityKind = item.Activity.Kind
		}
		tool.Title = api.BoundWorkerText(cleanWorkerToolTitle(controller, call, tool.Kind, activityKind), 512)
	}
	contentOutput := ""
	if call.Content != nil {
		tool.Diffs = nil
		for _, block := range call.Content {
			switch block.Type {
			case "content", "terminal":
				encoded, err := json.Marshal(block.Content)
				var content struct{ Type, Text string }
				if err == nil && json.Unmarshal(encoded, &content) == nil && content.Type == "text" && len(contentOutput) < 16<<10 {
					if contentOutput != "" {
						contentOutput += "\n"
					}
					contentOutput = api.BoundWorkerText(contentOutput+api.WorkerOutputText(content.Text), 16<<10)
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
		if contentOutput != "" {
			tool.Output = contentOutput
		}
	}
	if contentOutput == "" {
		if result, ok := workerToolRawOutputResult(item, call, tool); ok {
			tool.Output = api.BoundWorkerText(api.WorkerOutputText(result), 16<<10)
		} else if data, startZero, ok := workerToolTerminalOutput(call); ok {
			chunk := api.WorkerOutputText(data)
			if startZero {
				tool.Output = api.BoundWorkerText(chunk, 16<<10)
			} else if len(tool.Output) < 16<<10 {
				tool.Output = api.BoundWorkerText(tool.Output+chunk, 16<<10)
			}
		}
	}
	if exitCode := workerToolExitCode(item, call, tool); exitCode != nil {
		tool.ExitCode = exitCode
	}
	item.WorkerTool = &tool
}

func confirmedKernelToolName(controller wire.ControllerKind, call wire.ACPToolCallUpdate) string {
	if controller != wire.ControllerKindKernel {
		return ""
	}
	meta := value(call.Meta)
	caelis, _ := meta["caelis"].(map[string]any)
	runtime, _ := caelis["runtime"].(map[string]any)
	toolMeta, _ := runtime["tool"].(map[string]any)
	name := value(call.Name)
	native, _ := toolMeta["name"].(string)
	if name != "" && native != "" && name != native {
		return ""
	}
	if name == "" {
		name = native
	}
	return name
}

func isRedundantToolTitlePrefix(name, kind, activityKind string) bool {
	effective := strings.ToLower(strings.TrimSpace(kind))
	if effective == "" {
		effective = strings.ToLower(strings.TrimSpace(activityKind))
	}
	switch name {
	case "RunCommand":
		return effective == "execute"
	case "Read", "ReadFile":
		return effective == "read"
	case "Write", "Edit", "Patch", "Delete", "Move":
		return effective == "edit" || effective == "delete" || effective == "move"
	case "Grep", "Glob", "Search":
		return effective == "search"
	case "List":
		return effective == "list"
	case "WebSearch":
		return effective == "search" || effective == "web"
	case "WebFetch":
		return effective == "fetch" || effective == "read"
	default:
		return false
	}
}

func cleanWorkerToolTitle(controller wire.ControllerKind, call wire.ACPToolCallUpdate, kind, activityKind string) string {
	title := value(call.Title)
	name := confirmedKernelToolName(controller, call)
	if name == "" || !isRedundantToolTitlePrefix(name, kind, activityKind) {
		return title
	}
	rest, ok := strings.CutPrefix(title, name)
	if !ok || len(rest) == 0 || (rest[0] != ' ' && rest[0] != '\t') {
		return title
	}
	trimmed := strings.TrimLeft(rest, " \t")
	if trimmed == "" {
		return title
	}
	return trimmed
}

func isWorkerCommandTool(item *api.Item, call wire.ACPToolCallUpdate, tool api.WorkerTool) bool {
	switch strings.ToLower(strings.TrimSpace(tool.Kind)) {
	case "execute", "terminal", "command", "shell":
		return true
	}
	if item.Activity != nil && item.Activity.Kind == "execute" {
		return true
	}
	if value(call.Name) == "RunCommand" {
		return true
	}
	meta := value(call.Meta)
	if _, ok := meta["terminal_output"]; ok {
		return true
	}
	if _, ok := meta["terminal_exit"]; ok {
		return true
	}
	_, ok := meta["terminal_info"]
	return ok
}

func workerToolJSONInt(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		i := int(n)
		if float64(i) == n {
			return i, true
		}
	case int:
		return n, true
	case int64:
		return int(n), true
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return int(i), true
		}
	}
	return 0, false
}

func workerToolRawOutputResult(item *api.Item, call wire.ACPToolCallUpdate, tool api.WorkerTool) (string, bool) {
	if value(call.Name) == "PublishArtifact" || (!isWorkerCommandTool(item, call, tool) && tool.Caelis == nil) {
		return "", false
	}
	output, _ := call.RawOutput.(map[string]any)
	result, ok := output["result"].(string)
	if !ok || result == "" {
		return "", false
	}
	return result, true
}

func workerToolTerminalOutput(call wire.ACPToolCallUpdate) (data string, startZero, ok bool) {
	meta := value(call.Meta)
	term, _ := meta["terminal_output"].(map[string]any)
	data, _ = term["data"].(string)
	if data == "" {
		return "", false, false
	}
	caelis, _ := meta["caelis"].(map[string]any)
	runtime, _ := caelis["runtime"].(map[string]any)
	task, _ := runtime["task"].(map[string]any)
	if start, hasStart := workerToolJSONInt(task["output_start_cursor"]); hasStart && start == 0 {
		startZero = true
	}
	return data, startZero, true
}

func workerToolExitCode(item *api.Item, call wire.ACPToolCallUpdate, tool api.WorkerTool) *int {
	meta := value(call.Meta)
	if termExit, ok := meta["terminal_exit"].(map[string]any); ok {
		for _, key := range []string{"exit_code", "exitCode"} {
			if code, ok := workerToolJSONInt(termExit[key]); ok {
				return &code
			}
		}
	}
	caelis, _ := meta["caelis"].(map[string]any)
	runtime, _ := caelis["runtime"].(map[string]any)
	if task, ok := runtime["task"].(map[string]any); ok {
		for _, key := range []string{"exit_code", "exitCode"} {
			if code, ok := workerToolJSONInt(task[key]); ok {
				return &code
			}
		}
	}
	if isWorkerCommandTool(item, call, tool) {
		if output, ok := call.RawOutput.(map[string]any); ok {
			for _, key := range []string{"exit_code", "exitCode"} {
				if code, ok := workerToolJSONInt(output[key]); ok {
					return &code
				}
			}
		}
	}
	return nil
}
