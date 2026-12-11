//go:build linux || darwin

package websurface

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/desktop"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/secretstore"
)

func TestChannelRemovalConfirmsRenamedCheckpointBeforeCleanup(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("requires ordinary-user directory permissions")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	for channel, original := range map[string]string{
		"telegram": `{"version":1,"enabled":true,"botId":10,"bot":"fixture_bot","chatId":20,"userId":20,"inputs":{},"messages":{}}`,
		"weixin":   `{"version":1,"enabled":true,"botId":"synthetic-bot","ownerId":"synthetic-owner","baseURL":"https://ilinkai.weixin.qq.com","inputs":{},"outputs":{}}`,
	} {
		t.Run(channel, func(t *testing.T) {
			root := t.TempDir()
			t.Cleanup(func() { _ = os.Chmod(root, 0700) })
			chmod := func(mode os.FileMode) {
				t.Helper()
				if err := os.Chmod(root, mode); err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(root, channel+".json")
			if err := localstate.WriteConfirmed(path, json.RawMessage(original)); err != nil {
				t.Fatal(err)
			}
			const synthetic = "SYNTHETIC_channel_removal_credential"
			account := fmt.Sprintf("%x", sha256.Sum256([]byte(root)))
			credentials := &secretstore.FileStore{Root: filepath.Join(root, "Credentials"), Namespace: channel}
			if err := credentials.Save(account, synthetic); err != nil {
				t.Fatal(err)
			}
			assertCredential := func() {
				t.Helper()
				if value, err := credentials.Load(account); err != nil || value != synthetic {
					t.Fatal("cleanup touched the credential before its checkpoint was confirmed")
				}
			}
			open := func() (*Server, func(), func()) {
				t.Helper()
				core, surface, err := desktop.NewHeadlessProduct(root, nil)
				if err != nil {
					t.Fatal(err)
				}
				server, err := New(Config{Directory: filepath.Join(root, "Web"), Origins: []string{testOrigin}},
					Services{Backend: backend.NewService(testEngine{}, nil, nil, nil, nil), Surface: surface},
					fstest.MapFS{"web.html": {Data: []byte("Fixture")}})
				if err != nil {
					core.Close()
					t.Fatal(err)
				}
				closeFixture := sync.OnceFunc(func() { server.Close(); core.Close() })
				t.Cleanup(closeFixture)
				if channel == "telegram" {
					return server, closeFixture, core.Telegram.Start
				}
				return server, closeFixture, core.Weixin.Start
			}
			server, closeFirst, _ := open()
			c := pairClient(t, server)
			prefix := "/api/v1/channels/"
			status := func() *httptest.ResponseRecorder {
				return c.request(prefix+channel+"-status", map[string]any{"args": []string{}})
			}
			type state struct {
				Enabled, Paired          bool
				RemovalID, RemovalTarget string
			}
			assertPending := func(response *httptest.ResponseRecorder, expected string) string {
				t.Helper()
				var view struct{ Value state }
				var disk state
				body, err := os.ReadFile(path)
				if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &view) != nil ||
					err != nil || json.Unmarshal(body, &disk) != nil || disk.Enabled || view.Value.Enabled ||
					view.Value.Paired || view.Value.RemovalTarget != "" || disk.RemovalID == "" ||
					view.Value.RemovalID != disk.RemovalID || (expected != "" && expected != disk.RemovalID) {
					t.Fatal("live state and visible removal checkpoint disagree")
				}
				assertCredential()
				return disk.RemovalID
			}
			target := readChannelRemovalTarget(t, status())
			chmod(0300)
			if err := localstate.SyncParent(path); !errors.Is(err, os.ErrPermission) {
				t.Fatal("fixture did not deny the actual parent open")
			}
			first := map[string]any{"id": "fixture-removal-parent-sync", "args": []string{target}}
			forget := prefix + "forget-" + channel
			checkUnconfirmed := func() {
				t.Helper()
				got := c.request(forget, first)
				var response struct{ Error string }
				receipt := operationResponse(t, c.s, c, "fixture-removal-parent-sync")
				if got.Code != 409 || json.Unmarshal(got.Body.Bytes(), &response) != nil ||
					response.Error != "operation_unconfirmed" || receipt["state"] != "complete" ||
					receipt["error"] != "operation_unconfirmed" {
					t.Fatal("original operation lost its unconfirmed receipt", got.Code)
				}
			}
			checkUnconfirmed()
			removalID := assertPending(status(), "")
			finish := prefix + "finish-" + channel + "-removal"
			assertPending(c.request(finish, map[string]any{"id": "fixture-removal-still-blocked", "args": []string{removalID}}), removalID)

			closeFirst()
			chmod(0700)
			var start func()
			c.s, _, start = open()
			chmod(0300)
			start()
			assertPending(status(), removalID)
			checkUnconfirmed()

			chmod(0700)
			assertPending(c.request(finish, map[string]any{"id": "fixture-removal-wrong-cleanup", "args": []string{"fixture-other-cleanup"}}), removalID)
			if got := c.request(finish, map[string]any{"id": "fixture-removal-parent-recovered", "args": []string{removalID}}); got.Code != 200 || containsPendingRemoval(got.Body.Bytes()) {
				t.Fatal("matching retry did not finish after the parent recovered", got.Code)
			}
			if _, err := credentials.Load(account); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("credential still exists after confirmed cleanup")
			}
			checkUnconfirmed()
		})
	}
}
