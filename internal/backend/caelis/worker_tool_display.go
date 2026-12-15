package caelis

import (
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

// Caelis can also host ACP agents. Only kernel invocations have native tool
// semantics. Titles and output text are never evidence of the invocation.
func workerToolDisplay(controller wire.ControllerKind, call wire.ACPToolCallUpdate, previous *api.CaelisToolDisplay) *api.CaelisToolDisplay {
	if controller != wire.ControllerKindKernel {
		return nil
	}
	meta := value(call.Meta)
	caelis, _ := meta["caelis"].(map[string]any)
	runtime, _ := caelis["runtime"].(map[string]any)
	tool, _ := runtime["tool"].(map[string]any)
	input, _ := call.RawInput.(map[string]any)
	output, _ := call.RawOutput.(map[string]any)
	name := value(call.Name)
	native, _ := tool["name"].(string)
	if name != "" && native != "" && name != native {
		return nil
	}
	if name == "" {
		name = native
	}
	if call.SessionUpdate == "tool_call_update" && previous != nil && name == "" {
		if previous.Action == "script" {
			name = "js_exec"
		} else {
			name = "Task"
		}
	}
	switch name {
	case "js_exec":
		display := api.CaelisToolDisplay{Action: "script"}
		if previous != nil && previous.Action == display.Action {
			display = *previous
		}
		source, _ := meta["code_mode_source"].(map[string]any)
		if file, ok := input["file"].(string); ok {
			display.File = api.BoundWorkerText(api.WorkerOutputText(file), 512)
		}
		code, _ := source["code"].(string)
		if code == "" {
			code, _ = input["code"].(string)
		}
		if code != "" {
			display.Code = api.BoundWorkerText(api.WorkerOutputText(code), 16<<10)
		}
		return &display
	case "Task":
		// Control can provide action on the call, on its result, or in runtime
		// metadata. A sparse completion must retain the original action.
		action := ""
		for _, fields := range []map[string]any{tool, input, output} {
			if raw, ok := fields["action"]; ok {
				next, _ := raw.(string)
				next = strings.ToLower(strings.TrimSpace(next))
				if next == "" || action != "" && action != next {
					return nil
				}
				action = next
			}
		}
		switch action {
		case "wait", "read", "write", "cancel":
			return &api.CaelisToolDisplay{Action: action}
		case "":
			if previous != nil && previous.Action != "script" {
				return previous
			}
		}
	}
	return nil
}
