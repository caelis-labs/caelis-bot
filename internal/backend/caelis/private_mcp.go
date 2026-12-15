package caelis

import (
	"errors"
	"path/filepath"
	"slices"

	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

const privateBotService = "caelis_bot"
const privateBotPrefix = privateBotService + "__"

// A historical name alone does not establish ownership. Replace only the
// private stdio launch in this Notebook, never a same-named external server.
func checkResidentMCP(servers, resident []wire.SessionMCPServer) error {
	for _, next := range resident {
		if next.Name != privateBotService {
			continue
		}
		for _, old := range servers {
			if old.Name != privateBotService && old.Name != "caelis_tasks" {
				continue
			}
			if sameMCPServer(old, next) {
				continue
			}
			file := "resident-mcp-v2.json"
			if old.Name == "caelis_tasks" {
				file = "resident-mcp.json"
			}
			root := value(next.WorkDir)
			if root == "" || value(old.WorkDir) != root || old.Transport != "stdio" || value(old.Command) == "" || old.Url != nil ||
				!slices.Equal(old.Args, []string{"--bot-tools", filepath.Join(root, ".bot-runtime", file)}) {
				return errors.New("reserved resident MCP name conflict")
			}
		}
	}
	return nil
}

func withResidentMCP(servers, resident []wire.SessionMCPServer) ([]wire.SessionMCPServer, error) {
	if err := checkResidentMCP(servers, resident); err != nil {
		return nil, err
	}
	for _, server := range resident {
		if server.Name == privateBotService {
			filtered := slices.DeleteFunc(slices.Clone(servers), func(v wire.SessionMCPServer) bool { return v.Name == privateBotService || v.Name == "caelis_tasks" })
			return append(filtered, server), nil
		}
	}
	return servers, nil
}

// manualMCPAction is read only when reconciling an original approval
// journal recorded by a previous Bot version.
type manualMCPAction struct {
	SessionID, PrincipalID, TurnID, RequestID, CallID, Name, Arguments string
}

func (a manualMCPAction) matchesReceipt(receipt wire.CommandResult) bool {
	return (value(receipt.SessionId) == "" || value(receipt.SessionId) == a.SessionID) &&
		(receipt.Target == nil || value(receipt.Target.TurnId) == "" || value(receipt.Target.TurnId) == a.TurnID)
}
