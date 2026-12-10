package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type profileResultFixture struct {
	compactTasks
	profiles []api.ModelProfile
}

func (f profileResultFixture) WorkerModelProfiles(context.Context, string) ([]api.ModelProfile, error) {
	return f.profiles, nil
}

func TestPrivateBridgeExposesWorkerProfilesToTextClients(t *testing.T) {
	profiles := make([]api.ModelProfile, 14)
	for i := range profiles {
		model := fmt.Sprintf("model-%02d", i)
		id := api.WorkerProfileID("codex", model)
		profiles[i] = api.ModelProfile{
			ID: id, Harness: "codex", DisplayName: model,
			Model: api.ModelOption{
				Profile: id, Model: model, Name: model, Description: strings.Repeat("Example capability. ", 23),
				DefaultEffort: "low", Efforts: []string{"low", "medium", "high"},
			},
		}
	}
	typedBytes, err := json.Marshal(map[string]any{"ok": true, "data": profiles})
	if err != nil {
		t.Fatal(err)
	}
	if len(typedBytes) <= 8<<10 || len(typedBytes) > 12<<10 {
		t.Fatalf("test must exercise a single large response, got %d bytes", len(typedBytes))
	}
	var want map[string]any
	if err := json.Unmarshal(typedBytes, &want); err != nil {
		t.Fatal(err)
	}
	typedBytes = encoded(want)
	r, _, _ := fixture(t)
	if err := r.ConfigureTasks(&profileResultFixture{profiles: profiles}, nil); err != nil {
		t.Fatal(err)
	}
	b, err := Serve(r)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	const request = `{"jsonrpc":"2.0","id":1,"method":"initialize"}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"bot_tasks","arguments":{"request":{"type":"profiles","environment":"local"}}}}
`
	env := b.Config("fixture").Env
	var out bytes.Buffer
	if err := runStdio(strings.NewReader(request), &out, func(key string) string { return env[key] }); err != nil {
		t.Fatal(err)
	}
	d := json.NewDecoder(&out)
	for {
		var reply struct {
			ID     int            `json:"id"`
			Result api.ToolResult `json:"result"`
		}
		if err := d.Decode(&reply); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		if reply.ID != 2 {
			continue
		}
		result := reply.Result
		if result.IsError || !bytes.Equal(encoded(result.StructuredContent), typedBytes) {
			t.Fatal("structured catalog differs from the returned profiles")
		}
		if len(result.Content) != 1 || result.Content[0]["type"] != "text" {
			t.Fatal("missing MCP text block")
		}
		var textResult map[string]any
		if err := json.Unmarshal([]byte(result.Content[0]["text"]), &textResult); err != nil {
			t.Fatal("text-only client couldn't decode the model profiles", err)
		}
		if !bytes.Equal(encoded(textResult), typedBytes) {
			t.Fatal("text-only client did not receive the exact model profiles")
		}
		return
	}
	t.Fatal("MCP tools/call response not found")
}
