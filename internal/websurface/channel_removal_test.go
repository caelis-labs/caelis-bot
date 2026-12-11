package websurface

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"testing/fstest"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/desktop"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/secretstore"
)

func TestChannelRemovalKeepsWebRetryOnOriginalCleanup(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("Web service requires Unix private filesystem")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	for channel, paired := range map[string]string{
		"telegram": `{"version":1,"enabled":false,"botId":10,"bot":"fixture_bot","chatId":20,"userId":20,"inputs":{},"messages":{}}`,
		"weixin":   `{"version":1,"enabled":false,"botId":"synthetic-bot","ownerId":"synthetic-owner","baseURL":"https://ilinkai.weixin.qq.com","inputs":{},"outputs":{}}`,
	} {
		t.Run(channel, func(t *testing.T) {
			root := t.TempDir()
			statePath := filepath.Join(root, channel+".json")
			writePair := func() {
				t.Helper()
				if err := localstate.WriteConfirmed(statePath, json.RawMessage(paired)); err != nil {
					t.Fatal(err)
				}
			}
			newFixture := func() *client {
				t.Helper()
				core, surface, err := desktop.NewHeadlessProduct(root, nil)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { core.Close() })
				s, err := New(Config{Directory: filepath.Join(t.TempDir(), "Web"), Origins: []string{testOrigin}}, Services{
					Backend: backend.NewService(testEngine{}, func([]string) ([]api.InputFile, error) { return nil, nil }, nil, nil, nil),
					Surface: surface,
				}, fstest.MapFS{"web.html": {Data: []byte("Fixture")}})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(s.Close)
				return pairClient(t, s)
			}
			path := "/api/v1/channels/"
			writePair()
			c := newFixture()

			credentialRoot := filepath.Join(root, "Credentials")
			if err := os.MkdirAll(credentialRoot, 0700); err != nil {
				t.Fatal(err)
			}
			credentialObstruction := filepath.Join(credentialRoot, channel)
			if err := os.WriteFile(credentialObstruction, nil, 0600); err != nil {
				t.Fatal(err)
			}
			// Make a confirmed write fail before any credential operation.
			if err := os.Remove(statePath); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(statePath, 0700); err != nil {
				t.Fatal(err)
			}
			target := readChannelRemovalTarget(t, c.request(path+channel+"-status", map[string]any{"args": []string{}}))
			body := map[string]any{"id": "fixture-first-channel-forget", "args": []string{target}}
			if response := c.request(path+"forget-"+channel, body); response.Code != 409 {
				t.Fatal("expected a known first-checkpoint refusal", response.Code)
			}
			if got := operationResponse(t, c.s, c, "fixture-first-channel-forget"); got["error"] != "operation_rejected" {
				t.Fatal("first-checkpoint failure stranded the Web invocation")
			}
			if err := os.Remove(statePath); err != nil {
				t.Fatal(err)
			}
			writePair()
			body["id"] = "fixture-explicit-channel-forget"
			response := c.request(path+"forget-"+channel, body)
			var result struct {
				Value struct {
					Paired    bool   `json:"paired"`
					RemovalID string `json:"removalId"`
				} `json:"value"`
			}
			if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &result) != nil || result.Value.Paired || result.Value.RemovalID == "" {
				t.Fatal("durable unpairing did not return a retryable cleanup receipt", response.Code)
			}
			if err := os.Remove(credentialObstruction); err != nil {
				t.Fatal(err)
			}
			credential := &secretstore.FileStore{Root: credentialRoot, Namespace: channel}
			account := fmt.Sprintf("%x", sha256.Sum256([]byte(root)))
			if err := credential.Save(account, "SYNTHETIC_removal_value"); err != nil {
				t.Fatal(err)
			}
			finishPath := path + "finish-" + channel + "-removal"
			retry := map[string]any{"id": "fixture-explicit-channel-cleanup", "args": []string{result.Value.RemovalID}}
			if response = c.request(finishPath, retry); response.Code != 200 || containsPendingRemoval(response.Body.Bytes()) {
				t.Fatal("matching explicit cleanup did not finish", response.Code)
			}
			if _, err := credential.Load(account); err == nil {
				t.Fatal("the synthetic credential survived the matching cleanup")
			}
			writePair()
			c = newFixture()
			if err := credential.Save(account, "SYNTHETIC_replacement_value"); err != nil {
				t.Fatal(err)
			}
			retry["id"] = "fixture-stale-channel-cleanup"
			if response = c.request(finishPath, retry); response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &result) != nil || !result.Value.Paired {
				t.Fatal("a stale cleanup changed the replacement pairing")
			}
			if value, err := credential.Load(account); err != nil || value != "SYNTHETIC_replacement_value" {
				t.Fatal("a stale cleanup touched the replacement credential")
			}
		})
	}
}

func containsPendingRemoval(body []byte) bool {
	var result struct {
		Value map[string]any `json:"value"`
	}
	return json.Unmarshal(body, &result) != nil || result.Value["removalId"] != nil
}

// Read the target through the same status route the confirmation uses.
func readChannelRemovalTarget(t *testing.T, response *httptest.ResponseRecorder) string {
	t.Helper()
	var result struct {
		Value struct{ RemovalTarget string }
	}
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &result) != nil || result.Value.RemovalTarget == "" {
		t.Fatalf("connection has no removal target: HTTP %d", response.Code)
	}
	return result.Value.RemovalTarget
}
