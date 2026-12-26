package tasks

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
)

// Every ledger since v1 includes both fields, even without tasks. Only a
// missing file authorizes creation of a new, empty ledger.
func (m *Manager) loadLedger(data []byte) error {
	var saved state
	if json.Unmarshal(data, &saved) != nil || saved.Version != 1 || saved.Records == nil {
		return errors.New(m.text("host.taskLedgerUnreadable"))
	}
	m.quarantined = make(map[string]*record)
	for id, r := range saved.Records {
		if id == "" || r == nil || r.View.ID != id || r.Provider == "" || !r.validRequestIndex() {
			m.quarantined[id] = r
			delete(saved.Records, id)
			continue
		}
		if r.FollowupBaseExecution != "" && r.UserFollowup != "" {
			if r.ContinuationBases == nil {
				r.ContinuationBases = map[string]string{}
			}
			r.ContinuationBases[r.UserFollowup] = r.FollowupBaseExecution
			r.FollowupBaseExecution = ""
		}
		if r.View.Status == "unavailable" {
			r.View.Status = "unknown"
		}
	}
	m.state = saved
	if len(m.quarantined) != 0 {
		// Decode raw values only for a damaged ledger. Unknown fields, missing
		// owners and original bytes must survive saves of unrelated tasks.
		var source struct {
			Records map[string]json.RawMessage `json:"records"`
		}
		if json.Unmarshal(data, &source) != nil {
			return errors.New(m.text("host.taskLedgerUnreadable"))
		}
		for i, id := range slices.Sorted(maps.Keys(m.quarantined)) {
			raw := source.Records[id]
			if len(raw) == 0 {
				return errors.New(m.text("host.taskLedgerUnreadable"))
			}
			if i != 0 {
				m.quarantinedJSON = append(m.quarantinedJSON, ',')
			}
			key, _ := json.Marshal(id)
			m.quarantinedJSON = append(m.quarantinedJSON, key...)
			m.quarantinedJSON = append(m.quarantinedJSON, ':')
			m.quarantinedJSON = append(m.quarantinedJSON, raw...)
		}
	}
	encoded, err := m.encodeLedger()
	m.persisted = string(encoded)
	return err
}

// Requests is the admission index for inputs. An older task may have no
// operation journal, but a surviving receipt must not look like new input.
// Stop operations have independent identities outside the input index.
func (r *record) validRequestIndex() bool {
	inputs := make(map[string]bool, len(r.Requests))
	for _, id := range r.Requests {
		if id == "" || inputs[id] {
			return false
		}
		inputs[id] = true
	}
	for id, op := range r.Operations {
		if id == "" || op.RequestID != id || op.TaskID != r.View.ID || op.Fingerprint == "" {
			return false
		}
		switch op.Kind {
		case "start", "send":
			if !inputs[id] {
				return false
			}
		case "stop":
			if inputs[id] {
				return false
			}
		default:
			return false
		}
	}
	for id := range r.RequestOutcomes {
		if !inputs[id] && r.Operations[id].Kind != "stop" {
			return false
		}
	}
	return (r.UserFollowup == "" || inputs[r.UserFollowup]) &&
		indexedInputs(inputs, r.RequestFingerprints) && indexedInputs(inputs, r.ConfirmedRequests) &&
		indexedInputs(inputs, r.RequestRejections) && indexedInputs(inputs, r.ContinuationBases) &&
		indexedInputs(inputs, r.InputPaths) && indexedInputs(inputs, r.InputReferences)
}

func indexedInputs[V any](inputs map[string]bool, evidence map[string]V) bool {
	for id := range evidence {
		if !inputs[id] {
			return false
		}
	}
	return true
}

func (m *Manager) encodeLedger() ([]byte, error) {
	if len(m.quarantinedJSON) == 0 {
		return json.Marshal(m.state)
	}
	// encoding/json reformats RawMessage. Reopen the two encoded objects at
	// their closing braces to append the immutable entries verbatim.
	header, err := json.Marshal(struct {
		state
		Records any `json:"records,omitempty"`
	}{state: m.state})
	if err != nil {
		return nil, err
	}
	active, err := json.Marshal(m.state.Records)
	if err != nil {
		return nil, err
	}
	body := append(header[:len(header)-1], `,"records":`...)
	body = append(body, active[:len(active)-1]...)
	if len(m.state.Records) != 0 {
		body = append(body, ',')
	}
	body = append(body, m.quarantinedJSON...)
	return append(body, '}', '}'), nil
}

// A later native sample can repeat any surviving task identity. An original
// operation can retain the task ID even if its view and map key are lost.
func (m *Manager) quarantinedTask(id string) bool {
	if _, found := m.quarantined[id]; found {
		return true
	}
	for _, r := range m.quarantined {
		if r == nil {
			continue
		}
		if r.View.ID == id {
			return true
		}
		for _, operation := range r.Operations {
			if operation.TaskID == id {
				return true
			}
		}
	}
	return false
}
