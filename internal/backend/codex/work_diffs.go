package codex

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

const (
	workerEditPreviewBudget = 32 << 10
	workerFilePreviewLimit  = 8 << 10
	workerFilePathLimit     = 1024
)

// All native paths survive the preview budget. Share it across the remaining
// files so an early long patch cannot consume the later files' previews.
func workerFileDiffs(changes []nativeChange, completed bool) []api.WorkerDiff {
	out := make([]api.WorkerDiff, 0, len(changes))
	remaining := workerEditPreviewBudget
	for i, change := range changes {
		diff := api.WorkerDiff{Path: api.BoundWorkerText(change.Path, workerFilePathLimit)}
		if diff.Path != change.Path {
			diff.PathKey = opaque(change.Path)
		}
		var kind struct {
			Type     string  `json:"type"`
			MovePath *string `json:"move_path"`
		}
		if len(change.Kind) > 0 && json.Unmarshal(change.Kind, &kind) != nil {
			kind.Type = "unknown"
		}
		if completed && change.Diff != "" {
			switch kind.Type {
			case "add":
				diff.Stats = &api.WorkerDiffStats{Added: textLineCount(change.Diff)}
			case "delete":
				diff.Stats = &api.WorkerDiffStats{Removed: textLineCount(change.Diff)}
			case "update", "":
				// Older projections can omit kind. A validated hunk is still evidence.
				patch := change.Diff
				if kind.MovePath != nil {
					patch = strings.TrimSuffix(patch, "\n\nMoved to: "+*kind.MovePath)
				}
				diff.Stats = workerUnifiedDiffStats(patch)

			}
		}
		limit := min(workerFilePreviewLimit, remaining/(len(changes)-i))
		preview := change.Diff
		if len(preview) > limit {
			diff.Truncated = true
			preview = ""
			if limit > len("…") {
				preview = api.BoundWorkerText(change.Diff, limit-len("…"))
			}
		}
		switch kind.Type {
		case "add":
			diff.After = preview
		case "delete":
			if preview != "" {
				diff.Before = &preview
			}
		default:
			diff.Patch = preview
		}
		remaining -= len(preview)
		out = append(out, diff)
	}
	return out
}

func textLineCount(text string) int {
	count := strings.Count(text, "\n")
	if !strings.HasSuffix(text, "\n") {
		count++
	}
	return count
}

var workerHunkHeader = regexp.MustCompile(`^@@ -[0-9]+(?:,([0-9]+))? \+[0-9]+(?:,([0-9]+))? @@(?: .*)?$`)

func workerHunkCount(value string) int {
	if value == "" {
		return 1
	}
	count, err := strconv.Atoi(value)
	if err != nil {
		return -1
	}
	return count
}

// A syntactically complete hunk proves which lines are changes. In a hunk,
// even "+++" and "---" can be file content. Reject partial and unknown formats.
func workerUnifiedDiffStats(patch string) *api.WorkerDiffStats {
	stats := api.WorkerDiffStats{}
	oldRemaining, newRemaining := 0, 0
	haveHunk, oldHeader, newHeader, haveLine := false, false, false, false
	for raw := range strings.Lines(patch) {
		line := strings.TrimRight(raw, "\r\n")
		switch {
		case strings.HasPrefix(line, "@@ "):
			header := workerHunkHeader.FindStringSubmatch(line)
			if header == nil || oldRemaining != 0 || newRemaining != 0 || oldHeader != newHeader {
				return nil
			}
			oldRemaining, newRemaining = workerHunkCount(header[1]), workerHunkCount(header[2])
			haveHunk, haveLine = true, false
		case !haveHunk && !oldHeader && strings.HasPrefix(line, "--- "):
			oldHeader = true
		case !haveHunk && oldHeader && !newHeader && strings.HasPrefix(line, "+++ "):
			newHeader = true
		case haveLine && line == `\ No newline at end of file`:
			haveLine = false
		case haveHunk && strings.HasPrefix(line, " "):
			oldRemaining--
			newRemaining--
			haveLine = true
		case haveHunk && strings.HasPrefix(line, "+"):
			stats.Added++
			newRemaining--
			haveLine = true
		case haveHunk && strings.HasPrefix(line, "-"):
			stats.Removed++
			oldRemaining--
			haveLine = true
		default:
			return nil
		}
		if oldRemaining < 0 || newRemaining < 0 {
			return nil
		}
	}
	if !haveHunk || oldRemaining != 0 || newRemaining != 0 {
		return nil
	}
	return &stats
}
