package api

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// ChatID keeps a local transcript identity distinct from its native item ID.
// An adapter's local IDs can be reused by any other Session.
func ChatID(owner, id string) string {
	if owner == "" || id == "" {
		return id
	}
	sum := sha256.Sum256([]byte(owner))
	prefix := "chat:" + hex.EncodeToString(sum[:16]) + ":"
	if strings.HasPrefix(id, prefix) {
		return id
	}
	return prefix + id
}

// NativeChatID returns the adapter-local ID behind a scoped transcript ID.
func NativeChatID(owner, id string) string {
	if owner == "" || !strings.HasPrefix(id, "chat:") {
		return id
	}
	prefix := strings.TrimSuffix(ChatID(owner, "item"), "item")
	return strings.TrimPrefix(id, prefix)
}

// CaelisChatOwner scopes transcript identities to the durable native binding.
func CaelisChatOwner(store, principal, session string) string {
	if store == "" || principal == "" || session == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(store + "\x00" + principal + "\x00" + session))
	return "caelis:" + hex.EncodeToString(sum[:16])
}

func IsCaelisChatOwner(owner string) bool { return strings.HasPrefix(owner, "caelis:") }
