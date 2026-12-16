package api

import (
	"strings"
	"unicode/utf8"
)

// WorkerReadFile is a desktop-only, session-scoped reader selection.
type WorkerReadFile struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
}

// WorkerTool carries typed display data without granting access to a path,
// terminal, tool invocation, or native request.
type WorkerTool struct {
	ReadFile *WorkerReadFile `json:"readFile,omitempty"`
	// Command is the native display string. It must never be used for execution or approval.
	Command          string             `json:"command,omitempty"`
	CommandTruncated bool               `json:"commandTruncated,omitempty"`
	Caelis           *CaelisToolDisplay `json:"caelis,omitempty"`
	Kind             string             `json:"kind,omitempty"`
	Title            string             `json:"title,omitempty"`
	Output           string             `json:"output,omitempty"`
	ExitCode         *int               `json:"exitCode,omitempty"`
	Diffs            []WorkerDiff       `json:"diffs,omitempty"`
	Plan             []WorkerPlanEntry  `json:"plan,omitempty"`
}

// CaelisToolDisplay is optional, bounded presentation data for native Worker
// tools. It deliberately carries no raw payload, task ID, or shell input.
type CaelisToolDisplay struct {
	Action string `json:"action"`
	File   string `json:"file,omitempty"`
	Code   string `json:"code,omitempty"`
}

type WorkerDiff struct {
	Path      string           `json:"path"`
	PathKey   string           `json:"pathKey,omitempty"` // Full path identity when Path is shortened.
	Before    *string          `json:"before,omitempty"`
	After     string           `json:"after,omitempty"`
	Patch     string           `json:"patch,omitempty"`
	Stats     *WorkerDiffStats `json:"stats,omitempty"`
	Truncated bool             `json:"truncated,omitempty"`
}

// WorkerDiffStats describes a complete native change, even if its preview is shortened.
type WorkerDiffStats struct {
	Added   int `json:"added"`
	Removed int `json:"removed"`
}

type WorkerPlanEntry struct {
	Text   string `json:"text"`
	Status string `json:"status"`
}

// BoundWorkerText keeps a valid UTF-8 prefix. The ellipsis marks omitted bytes.
func BoundWorkerText(text string, size int) string {
	if len(text) <= size {
		return text
	}
	for size > 0 && !utf8.RuneStart(text[size]) {
		size--
	}
	return text[:size] + "…"
}

// WorkerOutputText strips terminal control characters. Output is still plain
// selectable text, including provider-supplied command results.
func WorkerOutputText(text string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || r >= 32 && (r < 127 || r > 159) {
			return r
		}
		return -1
	}, text)
}

func WorkerStopToken(state WorkState) string {
	if state.StopPending || (state.Activity != "active" && state.Task.Status != "working" && state.Task.Status != "running" && state.Task.Status != "approval") {
		return ""
	}
	return WorkerStopTokenFor(state.Task.ID, state.StopExecutionKey, state.ExecutionKey)
}

func WorkerStopTokenFor(id, stopKey, executionKey string) string {
	if stopKey == "" {
		stopKey = executionKey
	}
	if stopKey == "" {
		return ""
	}
	return WorkFingerprint([2]string{id, stopKey})
}
