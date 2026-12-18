// Package protocoljson checks original request fields before typed SDK projections.
package protocoljson

import (
	"bytes"
	"encoding/json"
	"slices"
)

// Object keeps exact JSON member names and rejects duplicate members, even when the
// last value alone would have been supported by a normal JSON unmarshal.
func Object(raw json.RawMessage, allowed ...string) map[string]json.RawMessage {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil
	}
	fields := make(map[string]json.RawMessage, len(allowed))
	for decoder.More() {
		key, err := decoder.Token()
		name, ok := key.(string)
		if err != nil || !ok || !slices.Contains(allowed, name) || fields[name] != nil {
			return nil
		}
		var value json.RawMessage
		if decoder.Decode(&value) != nil {
			return nil
		}
		fields[name] = value
	}
	if _, err := decoder.Token(); err != nil || !json.Valid(raw) {
		return nil
	}
	return fields
}
