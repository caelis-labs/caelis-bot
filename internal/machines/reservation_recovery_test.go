package machines

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

func TestOpenRestoresOnlyReservationsThatMayHaveReachedPeer(t *testing.T) {
	root := t.TempDir()
	state := disk{
		Version: 2, ProfileID: "fixture",
		Profiles:          map[string]profile{},
		Routes:            map[string]string{"local-only": "machine", "prepared": "machine", "legacy": "machine", "dispatched": "machine"},
		Runtimes:          map[string]string{"local-only": "codex", "prepared": "codex", "legacy": "codex", "dispatched": "codex"},
		Reservations:      map[string]bool{"local-only": true, "prepared": true, "legacy": true},
		ReservationKeys:   map[string]string{"local-only": "rejected-lease", "prepared": "possible-remote-lease"},
		LocalReservations: map[string]bool{"local-only": true},
	}
	path := filepath.Join(root, "machines.json")
	if err := localstate.WriteConfirmed(path, state); err != nil {
		t.Fatal(err)
	}
	service, err := Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	if service.state.Routes["local-only"] != "" || service.state.Runtimes["local-only"] != "" ||
		service.state.Reservations["local-only"] || service.state.ReservationKeys["local-only"] != "" {
		t.Fatal("restored a route that had never admitted a remote request")
	}
	for _, id := range []string{"prepared", "legacy", "dispatched"} {
		if service.state.Routes[id] != state.Routes[id] || service.state.Runtimes[id] != state.Runtimes[id] ||
			service.state.Reservations[id] != state.Reservations[id] || service.state.ReservationKeys[id] != state.ReservationKeys[id] {
			t.Fatalf("lost original binding or lease for %s", id)
		}
	}
	// Reopening must classify the lease even when a checkpoint cleanup could
	// not replace the original file.
	data, err := os.ReadFile(path)
	var onDisk disk
	if err != nil || json.Unmarshal(data, &onDisk) != nil || !onDisk.LocalReservations["local-only"] {
		t.Fatalf("expected the original uncleaned checkpoint, err=%v", err)
	}
}
