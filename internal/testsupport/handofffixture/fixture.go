// Package handofffixture recreates the private record written by an older Bot.
package handofffixture

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// Pending writes the v1 wire format before resident startup. Keep it independent
// of the production reader so a schema change cannot silently migrate the test.
func Pending(t testing.TB, root string, call api.ToolInvocation, text string) string {
	t.Helper()
	path := filepath.Join(root, "handoff-"+call.Provider+".json")
	data, err := json.Marshal(map[string]any{
		"version": 1, "callId": call.CallID, "source": call.Session, "turn": call.Turn,
		"text": text, "digest": fmt.Sprintf("%x", sha256.Sum256([]byte(text))),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}
