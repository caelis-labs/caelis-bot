package acp

import (
	"encoding/base64"
	"strings"

	v2 "github.com/caelis-labs/acp-go-sdk/experimental/v2"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// Terminal records are Agent-owned ACP events. Display them as output and
// never execute a command, interpret escapes, or open an unrelated terminal.
func projectDraftTerminal(s *session, turn *turn, update *v2.SessionTerminalUpdate, chunk *v2.SessionUpdateTerminalOutputChunk) {
	id := v2.TerminalId("")
	if update != nil {
		id = update.TerminalId
	} else if chunk != nil {
		id = chunk.TerminalId
	}
	if id == "" {
		return
	}
	if turn.draftTerminalBytes == nil {
		turn.draftTerminalBytes = map[v2.TerminalId][]byte{}
	}
	raw, exists := turn.draftTerminalBytes[id]
	if !exists && len(turn.draftTerminalBytes) >= 24 {
		return
	}
	const limit = 16 << 10
	const capacity = limit + 1
	if update != nil {
		if update.OutputState() == v2.NullableFieldNull {
			raw = nil
		}
		if update.Output != nil {
			if value, ok := decodeTerminalPrefix(update.Output.Data, capacity); ok {
				raw = value
			}
		}
	}
	if chunk != nil && len(raw) < capacity {
		if value, ok := decodeTerminalPrefix(chunk.Data, capacity-len(raw)); ok {
			raw = append(raw, value...)
		}
	}
	turn.draftTerminalBytes[id] = raw

	key := turn.id + "/terminal/" + string(id)
	index := -1
	for i := len(s.Items) - 1; i >= 0 && s.Items[i].TurnKey == turn.id; i-- {
		if s.Items[i].ID == key {
			index = i
			break
		}
	}
	tool := api.WorkerTool{Kind: "terminal"}
	row := api.Item{ID: key, TurnKey: turn.id, Kind: "activity", Status: "running"}
	if index >= 0 {
		row = s.Items[index]
		tool = *row.WorkerTool
	}
	if update != nil && update.Command != nil {
		tool.Title = api.BoundWorkerText(*update.Command, 512)
	}
	if update != nil && update.ExitStatus != nil {
		row.Status = "completed"
		if code := update.ExitStatus.ExitCode; code != nil {
			n := int(*code)
			tool.ExitCode = &n
			if n != 0 {
				row.Status = "failed"
			}
		}
		if update.ExitStatus.Signal != nil {
			row.Status = "interrupted"
		}
	}
	tool.Output = api.WorkerOutputText(strings.ToValidUTF8(string(raw[:min(len(raw), limit)]), "�"))
	if len(raw) > limit {
		tool.Output += "…"
	}
	row.WorkerTool = &tool
	if index >= 0 {
		s.Items[index] = row
	} else {
		s.Items = append(s.Items, row)
	}
}

func decodeTerminalPrefix(encoded string, limit int) ([]byte, bool) {
	prefix := encoded[:min(len(encoded), base64.StdEncoding.EncodedLen(limit))]
	output, err := base64.StdEncoding.DecodeString(prefix)
	if err != nil {
		return nil, false
	}
	return output[:min(len(output), limit)], true
}
