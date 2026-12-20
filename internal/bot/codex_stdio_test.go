package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

func TestCodexStdioChild(t *testing.T) {
	if os.Getenv("BOT_TEST_STDIO_CHILD") != "1" {
		t.Skip("subprocess only")
	}
	if RunStdioArgs(nil, os.Stdin, os.Stdout) != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func codexChild(t *testing.T, env map[string]string) func(int, string, bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCodexStdioChild$")
	cmd.Env = []string{"BOT_TEST_STDIO_CHILD=1"}
	for key, value := range env {
		cmd.Env = append(cmd.Env, key+"="+value)
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = in.Close()
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	})
	dec := json.NewDecoder(out)
	io.WriteString(in, `{"jsonrpc":"2.0","method":"notifications/initialized"}`+"\n")
	return func(id int, op string, fail bool) {
		t.Helper()
		fmt.Fprintf(in, `{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"models","arguments":{"request":{"type":%q}}}}`+"\n", id, op)
		var reply struct {
			ID     int
			Result *api.ToolResult
		}
		if err := dec.Decode(&reply); err != nil || reply.ID != id || reply.Result == nil || reply.Result.IsError != fail {
			t.Fatalf("unexpected models %s response for call %d (decode error %v)", op, id, err)
		}
	}
}

type codexProfiles struct {
	compactTasks
	calls chan api.ToolInvocation
}

func (p *codexProfiles) WorkerModelProfiles(ctx context.Context, _ string) ([]api.ModelProfile, error) {
	call, _ := api.ToolInvocationFromContext(ctx)
	p.calls <- call
	return []api.ModelProfile{}, nil
}

func TestCodexStdioSurvivesBridgeRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bot.json")
	calls := make(chan api.ToolInvocation, 4)
	start := func() *Bridge {
		r, err := New(path, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.BindEngine(&conversationStateEngine{state: api.ConversationState{Session: "session", Turn: "turn", TurnKey: "key"}})
		if err = r.ConfigureTasks(&codexProfiles{calls: calls}, nil); err != nil {
			t.Fatal(err)
		}
		b, err := Serve(r)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(b.Close)
		return b
	}
	first := start()
	env := first.Config("fixture").Env
	if !filepath.IsAbs(env[codexConnectionEnv]) || env["CAELIS_BOT_TOKEN"] != "" || env["CAELIS_BOT_ENDPOINT"] != "" {
		t.Fatal("unexpected launch env")
	}
	retained := codexChild(t, env)
	retained(1, "environments", false)
	first.Close()
	retained(2, "list", true)
	second := start()
	if second.codexPath != first.codexPath || second.token == first.token || second.listener.Endpoint() == first.listener.Endpoint() {
		t.Fatal("incorrect rotation")
	}
	if second.authorizes(toolRequest{Token: first.token, Version: 2, ID: json.RawMessage("3"), Name: "models"}) {
		t.Fatal("old bearer accepted")
	}
	retained(3, "list", false)
	fresh := codexChild(t, env)
	fresh(4, "environments", false)
	fresh(5, "list", false)
	for _, id := range []string{"3", "5"} {
		select {
		case c := <-calls:
			if c.Provider != "codex" || c.CaelisMCP || c.Session != "session" || c.Turn != "turn" || c.TurnKey != "key" || c.CallID != id {
				t.Fatal("lost native invocation identity")
			}
		default:
			t.Fatal("missing profile lookup")
		}
	}
	if len(calls) != 0 {
		t.Fatal("replayed lookup")
	}
	second.Close()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if start().codexPath == first.codexPath {
		t.Fatal("new identity inherited old launch")
	}
	retained(6, "list", true)
}

func TestCodexStdioRejectsInvalidConnection(t *testing.T) {
	r, _, _ := fixture(t)
	b, err := Serve(r)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	env := b.Config("fixture").Env
	// Even a valid legacy pair must not override a broken binding.
	env["CAELIS_BOT_ENDPOINT"], env["CAELIS_BOT_TOKEN"] = b.listener.Endpoint(), b.token
	path := env[codexConnectionEnv]
	c, err := readCodexMCP(path)
	if err != nil {
		t.Fatal(err)
	}
	if RunStdioArgs([]string{path}, strings.NewReader(""), io.Discard) == nil {
		t.Fatal("Codex binding accepted by standard MCP")
	}
	check := func() {
		t.Helper()
		var out bytes.Buffer
		request := `{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"schedule","arguments":{"request":{"type":"context"}}}}
`
		if err := runStdio(strings.NewReader(request), &out, func(k string) string { return env[k] }); err != nil || !strings.Contains(out.String(), `"isError":true`) || strings.Contains(out.String(), b.token) || strings.Contains(out.String(), path) {
			t.Fatal("unsafe invalid connection handling")
		}
	}
	for _, change := range []func(*residentMCPConnection){
		func(c *residentMCPConnection) { c.Scope = "acp" },
		func(c *residentMCPConnection) { c.CodexPath = "" },
		func(c *residentMCPConnection) { c.CodexPath += "other" },
		func(c *residentMCPConnection) { c.Token = "invalid" },
	} {
		bad := c
		change(&bad)
		if err := localstate.Write(path, bad); err != nil {
			t.Fatal(err)
		}
		check()
	}
	if err := os.WriteFile(path, append(encoded(c), 'x'), 0600); err != nil {
		t.Fatal(err)
	}
	check()
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	check()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	check()
	if runtime.GOOS != "windows" {
		target := path + ".target"
		if err := localstate.Write(target, c); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
		check()
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(target, path); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0644); err != nil {
			t.Fatal(err)
		}
		check()
	}
}
