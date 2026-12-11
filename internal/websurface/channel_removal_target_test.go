package websurface

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/desktop"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/secretstore"
)

func TestChannelRemovalRejectsDelayedConfirmationForRepairedAccount(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("Web service requires Unix private filesystem")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	for _, channel := range []string{"telegram", "weixin"} {
		t.Run(channel, func(t *testing.T) {
			root := t.TempDir()
			credential := &secretstore.FileStore{Root: filepath.Join(root, "Credentials"), Namespace: channel}
			key := fmt.Sprintf("%x", sha256.Sum256([]byte(root)))
			forgetPath := "/api/v1/channels/forget-" + channel
			statePath := filepath.Join(root, channel+".json")
			makeSession := func(generation string) (closeFixture func(), server *Server, tabA, tabB *client) {
				t.Helper()
				doc := map[string]any{"version": 1, "enabled": false, "binding": "synthetic-" + generation, "inputs": map[string]string{}}
				if channel == "telegram" {
					doc["botId"] = 10
					doc["bot"] = "synthetic_bot"
					doc["owner"] = "Same display name"
					doc["messages"] = map[string]string{}
					doc["chatId"], doc["userId"] = 20, 20
				} else {
					doc["botId"] = "synthetic-bot"
					doc["ownerId"] = "same-owner@im.wechat"
					doc["baseURL"] = "https://ilinkai.weixin.qq.com"
					doc["outputs"] = map[string]string{}
				}
				if err := localstate.WriteConfirmed(statePath, doc); err != nil {
					t.Fatal(err)
				}
				if err := credential.Save(key, "SYNTHETIC_value_"+generation); err != nil {
					t.Fatal(err)
				}
				core, surface, err := desktop.NewHeadlessProduct(root, nil)
				if err != nil {
					t.Fatal(err)
				}
				s, err := New(Config{Directory: filepath.Join(root, "Web"), Origins: []string{testOrigin}}, Services{
					Backend: backend.NewService(testEngine{}, func([]string) ([]api.InputFile, error) { return nil, nil }, nil, nil, nil),
					Surface: surface,
				}, fstest.MapFS{"web.html": {Data: []byte("Fixture")}})
				if err != nil {
					core.Close()
					t.Fatal(err)
				}
				return sync.OnceFunc(func() { s.Close(); core.Close() }), s, pairClient(t, s), pairClient(t, s)
			}
			closeA, serverA, oldTab, otherTab := makeSession("A")
			defer closeA()
			statusPath := "/api/v1/channels/" + channel + "-status"
			statusRequest := map[string]any{"args": []string{}}
			targetA := readChannelRemovalTarget(t, oldTab.request(statusPath, statusRequest))
			original := map[string]any{"id": "fixture-settled-forget", "args": []string{targetA}}
			first := otherTab.request(forgetPath, original)
			if first.Code != 200 {
				t.Fatalf("first legitimate forget: %d", first.Code)
			}
			// A completed operation from before the argument was required must still
			// be readable by its original owner and fingerprint after an upgrade.
			const legacyID = "fixture-legacy-settled-forget"
			serverA.mu.Lock()
			serverA.operations[legacyID] = operation{
				Owner: sessionIDFor(otherTab), Digest: digest(forgetPath + "[]"), State: "complete",
				Value: json.RawMessage(`{"paired":false}`), At: time.Now().Unix(),
			}
			err := serverA.saveOperations()
			serverA.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			closeA()

			// Both pairings have the same native IDs and labels. B has a new binding.
			closeB, s, _, newTab := makeSession("B")
			defer closeB()
			targetB := readChannelRemovalTarget(t, newTab.request(statusPath, statusRequest))
			if targetA == targetB {
				t.Fatal("re-pairing did not change the removal target")
			}
			before, err := os.ReadFile(statePath)
			if err != nil {
				t.Fatal(err)
			}

			otherTab.s = s
			replay := otherTab.request(forgetPath, original)
			if replay.Code != 200 || !bytes.Equal(first.Body.Bytes(), replay.Body.Bytes()) {
				t.Fatal("replay did not return the original completed receipt", replay.Code)
			}

			legacyReplay := otherTab.request(forgetPath, map[string]any{"id": legacyID, "args": []string{}})
			if legacyReplay.Code != 200 || !bytes.Contains(legacyReplay.Body.Bytes(), []byte(`"paired":false`)) {
				t.Fatal("upgrade lost the original unbound receipt", legacyReplay.Code)
			}

			oldTab.s = s
			stale := map[string]any{"id": "fixture-delayed-forget", "args": []string{targetA}}
			rejectedResponse(t, oldTab.request(forgetPath, stale), "channel_removal_changed")
			receipt := operationResponse(t, s, oldTab, "fixture-delayed-forget")
			if receipt["state"] != "complete" || receipt["error"] != "operation_rejected" || receipt["detail"] != "channel_removal_changed" {
				t.Fatal("stale removal did not retain its terminal rejection")
			}
			rejectedResponse(t, oldTab.request(forgetPath, stale), "channel_removal_changed")

			legacy := map[string]any{"id": "fixture-unbound-forget", "args": []string{}}
			if got := oldTab.request(forgetPath, legacy); got.Code != 409 {
				t.Fatal("unbound legacy request was not rejected", got.Code)
			}
			after, err := os.ReadFile(statePath)
			if err != nil || !bytes.Equal(before, after) || readChannelRemovalTarget(t, newTab.request(statusPath, statusRequest)) != targetB {
				t.Fatal("stale request or receipt replay changed the replacement pairing")
			}
			if value, err := credential.Load(key); err != nil || value != "SYNTHETIC_value_B" {
				t.Fatal("stale request or receipt replay touched the replacement credential")
			}

			fresh := map[string]any{"id": "fixture-fresh-b-forget", "args": []string{targetB}}
			if got := newTab.request(forgetPath, fresh); got.Code != 200 || containsPendingRemoval(got.Body.Bytes()) {
				t.Fatal("explicit removal of B did not complete", got.Code)
			}
			if _, err := credential.Load(key); err == nil {
				t.Fatal("explicit removal left the synthetic credential behind")
			}
		})
	}
}
