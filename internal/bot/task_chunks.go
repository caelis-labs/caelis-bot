package bot

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"maps"
	"unicode/utf8"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// A cursor carries a version, the full SHA-256 binding and a byte offset.
// The 7 MiB transport limit fits in uint32. It grants no read authority.
const taskCursorSize = 1 + sha256.Size + 4

func taskCursor(binding [sha256.Size]byte, offset int) string {
	var raw [taskCursorSize]byte
	raw[0] = 1
	copy(raw[1:], binding[:])
	binary.BigEndian.PutUint32(raw[1+sha256.Size:], uint32(offset))
	return base64.RawURLEncoding.EncodeToString(raw[:])
}

func taskBinding(q map[string]any, execution, digest string) [sha256.Size]byte {
	return sha256.Sum256(encoded([]string{str(q, "type"), str(q, "task"), execution, digest}))
}

func taskCursorOffset(q map[string]any, digest string, binding [sha256.Size]byte, body []byte) (int, error) {
	token := str(q, "cursor")
	if token == "" {
		return 0, nil
	}
	var offset int
	strict := str(q, "type") == "read" && (str(q, "view") == "" || str(q, "view") == "result")
	if len(token) == base64.RawURLEncoding.EncodedLen(taskCursorSize) {
		raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
		if err != nil || len(raw) != taskCursorSize || raw[0] != 1 {
			return 0, errors.New("Worker result changed; restart the original read")
		}
		if !bytes.Equal(raw[1:1+sha256.Size], binding[:]) {
			// A read begun without an owner fingerprint can gain one.
			// Only accept the exact page originally read without that proof.
			unbound := taskBinding(q, "", digest)
			if strict || !bytes.Equal(raw[1:1+sha256.Size], unbound[:]) {
				return 0, errors.New("Worker result changed; restart the original read")
			}
		}
		offset = int(binary.BigEndian.Uint32(raw[1+sha256.Size:]))
	} else if strict {
		return 0, errors.New("Invalid result cursor. Restart the original read.")
	} else {
		// Older hosts bound only the exact page bytes.
		var err error
		offset, err = interactionOffset(token, digest, len(body))
		if err != nil {
			return 0, err
		}
	}
	if offset <= 0 || offset >= len(body) || !utf8.RuneStart(body[offset]) {
		return 0, errors.New("invalid Worker page offset")
	}
	return offset, nil
}

func taskChunks(value, q map[string]any, execution string) api.ToolResult {
	body := encoded(value["data"])
	sum := sha256.Sum256(body)
	digest := hex.EncodeToString(sum[:])
	binding := taskBinding(q, execution, digest)
	offset, err := taskCursorOffset(q, digest, binding, body)
	if err != nil {
		return compactError("cursor_invalid", err)
	}

	// Account for the actual envelope, including the failure, result
	// fingerprint and a fixed-size cursor. In already marshaled JSON only
	// quotes and backslashes need an extra byte inside another JSON string.
	data := map[string]any{"encoding": "json-chunk", "json": "", "offset": offset, "totalBytes": len(body), "sha256": digest, "complete": false, "nextCursor": taskCursor(binding, 0)}
	out := maps.Clone(value)
	out["data"] = data
	left := modelOutputBudget - len(encoded(out))
	end := offset
	for end < len(body) && left > 0 {
		if body[end] == '"' || body[end] == '\\' {
			if left < 2 {
				break
			}
			left--
		}
		left--
		end++
	}
	for end > offset && end < len(body) && !utf8.RuneStart(body[end]) {
		end--
	}
	if end == offset {
		return taskMessageTooLarge()
	}
	data["json"] = string(body[offset:end])
	if end == len(body) {
		data["complete"] = true
		delete(data, "nextCursor")
	} else {
		data["nextCursor"] = taskCursor(binding, end)
	}
	return compactValue(out, false)
}
