package codex

import (
	"bytes"
	"encoding/json"
	"maps"
	"strings"
	"unicode"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type fileTarget struct{ thread, turn, item string }

type filePreview struct {
	details  string
	complete bool
}

func readableFilePath(path string) bool {
	return path != "" && strings.TrimSpace(path) == path && !strings.ContainsFunc(path, func(r rune) bool {
		return !unicode.IsPrint(r) || r == unicode.ReplacementChar
	})
}

// PatchChangeKind is a tagged object. Decode its exact keys so duplicate
// directions and unrecognized move destinations cannot look like plain edits.
func fileChangeHeader(change nativeChange) string {
	dec := json.NewDecoder(bytes.NewReader(change.Kind))
	if start, err := dec.Token(); err != nil || start != json.Delim('{') {
		return ""
	}
	var action string
	var move *string
	var hasMove bool
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return ""
		}
		switch key {
		case "type":
			if action != "" || dec.Decode(&action) != nil || action == "" {
				return ""
			}
		case "move_path":
			if hasMove || dec.Decode(&move) != nil {
				return ""
			}
			hasMove = true
		default:
			return ""
		}
	}
	if end, err := dec.Token(); err != nil || end != json.Delim('}') {
		return ""
	}
	switch {
	case action == "add" && !hasMove:
		return "【新增】" + change.Path
	case action == "delete" && !hasMove:
		return "【删除】" + change.Path
	case action == "update" && move == nil:
		return "【修改】" + change.Path
	case action == "update" && move != nil && readableFilePath(*move) && *move != change.Path:
		return "【修改并移动】源文件 " + change.Path + "\n目标文件 " + *move
	}
	return ""
}

// The workbench can shorten both paths and patches. Capture the native changes
// before that projection, without putting Worker items in the resident timeline.
func fileChangePreview(changes []nativeChange) filePreview {
	var body strings.Builder
	complete := len(changes) > 0
	for _, change := range changes {
		if !readableFilePath(change.Path) {
			complete = false
			continue
		}
		header := fileChangeHeader(change)
		if header == "" {
			complete = false
			header = "【操作未确认】" + change.Path
		}
		body.WriteString(header)
		body.WriteByte('\n')
		if change.diffOmitted || len(change.Diff) > fileChangeDiffLimit || strings.TrimSpace(change.Diff) == "" {
			complete = false
		} else {
			body.WriteString(change.Diff)
		}
		body.WriteByte('\n')
	}
	return filePreview{body.String(), complete}
}

func (s *Session) observeWorkerFile(target fileTarget, item nativeItem) {
	delete(s.workerFiles, target)
	if target.turn == "" || target.item == "" || item.Type != "fileChange" || item.Status != "" && item.Status != "inProgress" ||
		s.childTerminals[opaque(target.thread, target.turn)] || s.supersededTaskRun(target.thread, target.turn) {
		return
	}
	// Only live proposals are eligible. A full cache degrades to desktop review.
	if len(s.workerFiles) >= workerTimelineLimit {
		return
	}
	preview := fileChangePreview(item.Changes)
	remaining := maxWireFrame
	for _, active := range s.workerFiles {
		remaining -= len(active.details)
	}
	if len(preview.details) <= remaining {
		s.workerFiles[target] = preview
	}
}

func (s *Session) forgetWorkerFiles(thread, turn string) {
	maps.DeleteFunc(s.workerFiles, func(t fileTarget, _ filePreview) bool {
		return t.thread == thread && (turn == "" || t.turn == turn)
	})
}

func (s *Session) approvalPreview(target fileTarget) filePreview {
	if target.turn == "" || target.item == "" {
		return filePreview{}
	}
	if target.thread != s.binding.ThreadID {
		if s.supersededTaskRun(target.thread, target.turn) {
			return filePreview{}
		}
		return s.workerFiles[target]
	}
	item := s.nativeItems[opaque(target.turn, target.item)]
	if item.Type != "fileChange" || item.ID != target.item || item.Status != "" && item.Status != "inProgress" {
		return filePreview{}
	}
	return fileChangePreview(item.Changes)
}

func (p *prompt) projectFileApproval(preview filePreview, root string, decisions []json.RawMessage) {
	p.view.TitleKey = "chat.approveFiles"
	p.view.FileChange = true
	p.view.Details = preview.details
	if !preview.complete {
		p.view.DiffOmitted = true
		p.view.NoticeKey = "chat.workbenchDiffTruncated"
	}
	if root != "" {
		p.view.Sections = append(p.view.Sections, api.ApprovalSection{TitleKey: "chat.grantDirectory", Text: root})
	}
	for _, d := range decisions {
		var id string
		if json.Unmarshal(d, &id) != nil {
			continue
		}
		if _, duplicate := p.choices[id]; duplicate {
			continue
		}
		choice := api.Choice{ID: id}
		switch id {
		case "accept", "acceptForSession":
			if preview.details == "" && root == "" {
				continue
			}
			choice.LabelKey = "chat.allowOnce"
			if id == "acceptForSession" {
				choice.LabelKey, choice.Scope = "chat.allowConversation", "conversation"
			}
		case "decline":
			choice.LabelKey = "chat.decline"
		case "cancel":
			choice.LabelKey = "chat.cancelOperation"
		default:
			continue
		}
		p.view.Choices = append(p.view.Choices, choice)
		p.choices[id] = map[string]string{"decision": id}
	}
	if len(p.view.Choices) == 0 {
		p.view.NoticeKey = "chat.nativeOptionsUnavailable"
	}
}
