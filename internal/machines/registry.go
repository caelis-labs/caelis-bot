package machines

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

var errInvalidRegistry = errors.New("machine store invalid")

// The same checks apply at startup, after repair, and when reconciling a
// mutation. Publish no profiles or grants from a partially decoded document.
func decodeRegistry(data []byte) (disk, error) {
	var value disk
	if json.Unmarshal(data, &value) != nil || (value.Version != 1 && value.Version != 2) ||
		value.ProfileID == "" || value.Profiles == nil || value.Routes == nil {
		return disk{}, errInvalidRegistry
	}
	if value.Runtimes == nil {
		if value.Version != 1 {
			return disk{}, errInvalidRegistry
		}
		value.Runtimes = map[string]string{}
	}
	for id, machine := range value.Routes {
		// Only v1 profiles froze their default while owning a task. A v2
		// default can change independently of the original execution owner.
		if value.Version == 1 && value.Runtimes[id] == "" {
			value.Runtimes[id] = value.Profiles[machine].View.Runtime
		}
		if id == "" || machine == "" || !api.SupportedWorkerHarness(value.Runtimes[id]) {
			return disk{}, errInvalidRegistry
		}
	}
	if len(value.Routes) != len(value.Runtimes) {
		return disk{}, errInvalidRegistry
	}
	value.initializeOptionalMaps()
	return value, nil
}

func (d *disk) initializeOptionalMaps() {
	if d.Mutations == nil {
		d.Mutations = map[string]api.MachineMutationResult{}
	}
	if d.Reservations == nil {
		d.Reservations = map[string]bool{}
	}
	if d.ReservationKeys == nil {
		d.ReservationKeys = map[string]string{}
	}
}

func (s *Service) restoreRegistry() error {
	data, err := localstate.ReadAfterWrites(s.registry)
	if err != nil {
		if os.IsNotExist(err) {
			// A dangling entry or a concurrently published registry is not
			// evidence that a new identity can be created.
			if _, statErr := os.Lstat(s.registry); !os.IsNotExist(statErr) {
				return errInvalidRegistry
			}
		}
		return err
	}
	value, err := decodeRegistry(data)
	if err != nil {
		if s.loadErr == nil {
			// An incomplete document may still identify the original owner.
			// Retain only that constraint while waiting for a valid repair.
			var header struct {
				ProfileID string `json:"profileId"`
			}
			if json.Unmarshal(data, &header) == nil {
				s.unavailableProfileID = header.ProfileID
			}
		}
		return err
	}
	if s.unavailableProfileID != "" && value.ProfileID != s.unavailableProfileID {
		return errInvalidRegistry
	}
	value.discardLocalReservations()
	for id, original := range s.unavailableRoutes {
		if value.Routes[id] != original.machine || original.runtime != "" && value.Runtimes[id] != original.runtime {
			return errInvalidRegistry
		}
	}
	if value.Version == 1 {
		if s.registry != filepath.Join(s.root, "machines.json") {
			return errInvalidRegistry
		}
		// Preserve the complete v1 source, including its original credentials.
		// Migrated profiles carry no v2 authorization.
		s.registry = filepath.Join(s.root, "machines-v2.json")
		value = migratedLegacy(value)
		s.legacyUnpublished = true
	}
	s.state = value
	s.unavailableProfileID = ""
	s.unavailableRoutes = nil
	return nil
}
