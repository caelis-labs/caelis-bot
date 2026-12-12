package caelis

import (
	"encoding/json"
	"testing"
)

func TestDTWReturnedApp(t *testing.T) {
	const app = "dev.caelis.bot.runtimeprobe"
	const header = `{"coverage":{"installed":true}}` + "\n\nApps (app, name, state)\n"
	const row = `  "dev.caelis.bot.runtimeprobe" "Bot Runtime Probe" running instances=1`
	call := func(tool, query string) map[string]any {
		return map[string]any{"type": "function_call", "name": tool, "call_id": "apps-call", "arguments": `{"query":"` + query + `"}`}
	}
	output := func(id, text string) map[string]any {
		return map[string]any{"type": "function_call_output", "call_id": id, "output": text}
	}
	request := func(items ...any) map[string]any { return map[string]any{"input": items} }
	apps := call("dtw__apps", app)
	found := output("apps-call", header+row)
	pair := func(text string) []map[string]any {
		return []map[string]any{request(apps, output("apps-call", text))}
	}
	for _, test := range []struct {
		name     string
		requests []map[string]any
		want     string
	}{
		{"compact table", pair(header + row), "apps-call"},
		{"JSON rows", pair(`{"apps":[{"app":"dev.caelis.bot.runtimeprobe","running":true}]}`), "apps-call"},
		{"echoed query", pair(`{"apps":[],"query":"dev.caelis.bot.runtimeprobe"}`), ""},
		{"different app", pair(header + `  "other.app" "dev.caelis.bot.runtimeprobe" running instances=1`), ""},
		{"stopped app", pair(header + `  "dev.caelis.bot.runtimeprobe" "Bot Runtime Probe" stopped`), ""},
		{"invalid metadata", pair("invalid\n\nApps (app, name, state)\n" + row), ""},
		{"query only", []map[string]any{request(apps)}, ""},
		{"different query", []map[string]any{request(call("dtw__apps", "other.app"), found)}, ""},
		{"different tool", []map[string]any{request(call("dtw__exec", app), found)}, ""},
		{"different ID", []map[string]any{request(apps, output("other-call", header+row))}, ""},
		{"separate requests", []map[string]any{request(apps), request(found)}, ""},
		{"quoted output", []map[string]any{request(apps, map[string]any{"type": "message", "content": []any{found}})}, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := dtwReturnedApp(test.requests, app); got != test.want {
				t.Fatalf("returned app call = %q, want %q", got, test.want)
			}
		})
	}
}

func TestDTWCompletedRead(t *testing.T) {
	const app, probe = "dev.caelis.bot.runtimeprobe", "BOT_RUNTIME_RESIDENT"
	args, err := json.Marshal(map[string]string{"app": app, "source": dtwReadSource(probe)})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		status, marker string
		observed       bool
		want           string
	}{
		{"completed", probe, true, "read-call"},
		{"failed", probe, true, ""},
		{"completed", probe, false, ""},
		{"completed", "BOT_RUNTIME_WORKER", true, ""},
	} {
		result, err := json.Marshal(map[string]any{"status": test.status, "result": map[string]any{"probe": test.marker, "observed": test.observed}})
		if err != nil {
			t.Fatal(err)
		}
		requests := []map[string]any{{"input": []any{
			map[string]any{"type": "function_call", "name": "dtw__exec", "call_id": "read-call", "arguments": string(args)},
			map[string]any{"type": "function_call_output", "call_id": "read-call", "output": string(result)},
		}}}
		if got := dtwCompletedRead(requests, app, probe); got != test.want {
			t.Errorf("completed read for %s = %q, want %q", result, got, test.want)
		}
	}
}
