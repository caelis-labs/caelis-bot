package weixin

import (
	"errors"
	"time"
)

// Keep the original durable inbox, cursor, delivery intents and pause setting.
// Close's existing join owns channel effects; no second delivery ledger exists.
func (b *Bridge) PrepareUpdate() error {
	b.configMu.Lock()
	defer b.configMu.Unlock()
	b.mu.Lock()
	// pollPair leaves its cancel function behind after confirmation/expiry.
	// That function's existence is not an active user interaction.
	pairing := b.candidate != nil || (b.state.BotID == "" && b.pairCancel != nil &&
		time.Now().Before(b.expires) && (b.phase == "pairing" || b.phase == "scanned" || b.phase == "verify"))
	if b.closed || b.loadErr || pairing || len(b.secretInbox) != 0 {
		b.mu.Unlock()
		return errors.New("channel interaction pending")
	}
	b.updating = true
	b.mu.Unlock()
	b.stopLocked()
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.secretInbox) != 0 {
		return errors.New("channel interaction pending")
	}
	return b.saveForUpdateLocked()
}

func (b *Bridge) ResumeAfterUpdate() {
	b.configMu.Lock()
	defer b.configMu.Unlock()
	b.mu.Lock()
	resume := b.updating && !b.closed
	b.updating = false
	b.mu.Unlock()
	if resume {
		b.startLocked()
	}
}

func (b *Bridge) CloseForUpdate() error {
	b.Close()
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.saveForUpdateLocked()
}

// Idle polls trust the last confirmed write. A handoff must also prove that
// the next process can read that exact checkpoint. Check the old generation
// before replacing it, then verify any newly published generation.
func (b *Bridge) saveForUpdateLocked() error {
	previous := b.savedDigest
	unchangedCanSkip := b.checkpointConfirmed && b.savedPath == b.path
	if previous != "" && b.savedPath == b.path {
		if err := b.verifySavedCheckpoint(); err != nil {
			return err
		}
	}
	if err := b.saveLocked(); err != nil || unchangedCanSkip && b.savedDigest == previous {
		return err
	}
	return b.verifySavedCheckpoint()
}

func (b *Bridge) verifySavedCheckpoint() error {
	if err := b.checkSavedFiles(); err != nil {
		// An unreadable ledger cannot authorize more work or be overwritten.
		b.loadErr, b.issue = true, "storage"
		return errors.New("storage")
	}
	return nil
}

func (b *Bridge) checkSavedFiles() error {
	var saved document
	if _, err := readCheckpointFile(b.path, b.savedDigest, weixinCheckpointLimit, &saved); err != nil {
		return err
	}
	if saved.Receipts != nil {
		for _, id := range saved.Receipts.Pages {
			if id == "" {
				continue
			}
			if err := b.readPayload(id, receiptPageLimit, nil); err != nil {
				return err
			}
		}
	}
	for _, item := range saved.Delivery.Queue {
		if item.Payload == "" {
			continue
		}
		if err := b.readPayload(item.Payload, deliveryPayloadLimit, nil); err != nil {
			return err
		}
	}
	return nil
}
