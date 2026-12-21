package plugins

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"unicode"
)

func secretKey(root, id string, revision uint64) string {
	sum := sha256.Sum256([]byte(root))
	return "plugin-" + hex.EncodeToString(sum[:8]) + "-" + id + "-" + fmt.Sprint(revision)
}

func validCredential(value string) bool {
	if value == "" || len(value) > 8192 {
		return false
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// ConfigureConnection saves a write-only credential in Bot's native secret
// store. The host normally confirms this state first and assembles Runtime
// capabilities in the background. Legacy synchronous callers may provide
// apply; the on-disk revision must precede reload because Codex can prewarm
// the new relay before apply returns.
func (m *Manager) ConfigureConnection(ctx context.Context, id, secret, caPEM string, clear bool, apply func(context.Context, Selection) error) (Snapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.entry(id)
	if !ok || e.Connection == nil {
		return m.snapshotLocked(), errors.New("plugin has no credential connection")
	}
	if e.Connection.Kind == "oauth" && !clear {
		return m.snapshotLocked(), errors.New("OAuth connection is not available")
	}
	if _, installed := m.state.Installed[id]; !installed {
		return m.snapshotLocked(), errors.New("plugin is not installed")
	}
	secret = strings.TrimSpace(secret)
	if !clear && !validCredential(secret) {
		return m.snapshotLocked(), errors.New("invalid credential")
	}
	if caPEM != "" {
		if !e.Connection.TrustCA || len(caPEM) > 64<<10 {
			return m.snapshotLocked(), errors.New("invalid CA certificate")
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(caPEM)) {
			return m.snapshotLocked(), errors.New("invalid CA certificate")
		}
	}
	current := m.state.Connections[id]
	if clear && !current.Configured {
		return m.snapshotLocked(), nil
	}
	if !clear && current.Configured {
		old, loadErr := m.secrets.Load(secretKey(m.root, id, current.Revision))
		if loadErr == nil && old == secret {
			if caPEM == "" {
				return m.snapshotLocked(), nil
			}
			previousCA, caErr := m.secrets.Load(secretKey(m.root, id, current.Revision) + "-ca")
			if caErr == nil && previousCA == caPEM {
				return m.snapshotLocked(), nil
			}
		}
	}
	currentState := m.state
	next := cloneState(currentState)
	next.Revision++
	next.ExplicitRevision = next.Revision
	record := connectionRecord{Revision: next.Revision, Configured: !clear, HasCA: !clear && (caPEM != "" || current.HasCA), RetiredOAuth: append([]uint64(nil), current.RetiredOAuth...)}
	if !clear && current.Mode == "oauth" {
		record.RetiredOAuth = append(record.RetiredOAuth, current.Revision)
	}
	if clear {
		record.RetiredOAuth = nil
	}
	next.Connections[id] = record
	newKeys := []string{}
	removeNew := func() error {
		var failures []error
		for _, key := range newKeys {
			if err := m.secrets.Delete(key); err != nil {
				failures = append(failures, fmt.Errorf("new credential cleanup failed: %w", err))
			}
		}
		return errors.Join(failures...)
	}
	if !clear {
		if caPEM == "" && current.HasCA {
			var loadErr error
			caPEM, loadErr = m.secrets.Load(secretKey(m.root, id, current.Revision) + "-ca")
			if loadErr != nil {
				return m.snapshotLocked(), errors.New("saved CA certificate unavailable")
			}
		}
		key := secretKey(m.root, id, record.Revision)
		newKeys = append(newKeys, key) // Save may have written before returning an error.
		if err := m.secrets.Save(key, secret); err != nil {
			return m.snapshotLocked(), errors.Join(errors.New("credential store unavailable"), removeNew())
		}
		if record.HasCA {
			key += "-ca"
			newKeys = append(newKeys, key)
			if err := m.secrets.Save(key, caPEM); err != nil {
				return m.snapshotLocked(), errors.Join(errors.New("credential store unavailable"), removeNew())
			}
		}
	}
	// A Codex reload can prewarm --plugin-mcp asynchronously. That process
	// reopens this document, rather than reading m.state in this process.
	if err := m.save(next); err != nil {
		failures := []error{err}
		if e := m.save(m.state); e != nil {
			failures = append(failures, fmt.Errorf("connection state restoration failed: %w", e))
		}
		failures = append(failures, removeNew())
		return m.snapshotLocked(), errors.Join(failures...)
	}
	m.state = next
	if clear {
		m.cancelOAuthLocked(id)
	}
	if apply != nil && m.state.Installed[id].Enabled {
		if err := apply(ctx, m.selectionLocked(next)); err != nil {
			// The adapter owns any Runtime rollback and uncertain operation
			// receipt. Do not issue another update under a new operation ID.
			restoreErr := m.save(currentState)
			m.state = currentState
			if restoreErr != nil {
				restoreErr = fmt.Errorf("connection state restoration failed: %w", restoreErr)
			}
			return m.snapshotLocked(), errors.Join(err, restoreErr, removeNew())
		}
	}
	// API-key workers load credentials at process start. Explicit clear revokes
	// OAuth grants too; replacement grants use ConfirmOAuthProjection instead.
	if current.Configured && (clear || current.Mode != "oauth") {
		if e.Connection.Kind == "oauth" || current.Mode == "oauth" {
			_ = m.revokeOAuthKey(id, current.Revision)
		} else {
			_ = m.secrets.Delete(secretKey(m.root, id, current.Revision))
		}
		if current.HasCA {
			_ = m.secrets.Delete(secretKey(m.root, id, current.Revision) + "-ca")
		}
	}
	if clear {
		for _, revision := range current.RetiredOAuth {
			_ = m.revokeOAuthKey(id, revision)
		}
	}
	return m.snapshotLocked(), nil
}
