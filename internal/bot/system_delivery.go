package bot

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/diagnosticlog"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

func (r *Runtime) ConfigureDiagnostics(log *diagnosticlog.Logger) {
	r.step.Lock()
	r.diagnostics = log
	r.reportEventFault()
	r.step.Unlock()
	if log != nil && r.deliveryErr != nil {
		r.deliveryWarning.Do(func() {
			record := diagnosticlog.Record{Component: "system_delivery", Code: "storage_unavailable"}
			if !record.SetLocalStateFailure(r.deliveryErr) {
				record.Fingerprint = diagnosticlog.Fingerprint([]byte(r.deliveryErr.Error()))
			}
			log.Write(record)
		})
	}
}

// Delivery contains no task, permission or event state. Retained identities are
// needed even after a producer is read/retired or the selected Runtime changes.
// Bodies stay at their source/native intent; this log stores only delivery facts.
type systemDeliveryRecord struct {
	Source      api.SystemSource `json:"source,omitempty"`
	Provider    string           `json:"provider,omitempty"`
	Fingerprint string           `json:"fingerprint,omitempty"`
	Outcome     string           `json:"outcome"`
}
type systemDeliveryLog struct {
	mu    sync.Mutex
	path  string
	state systemDeliveryState
}
type systemDeliveryState struct {
	Version              int                             `json:"version"`
	InteractionsMigrated bool                            `json:"interactionsMigrated,omitempty"`
	Records              map[string]systemDeliveryRecord `json:"records"`
}

func openSystemDeliveries(root string) (*systemDeliveryLog, error) {
	d := &systemDeliveryLog{path: filepath.Join(root, "system-deliveries.json"), state: systemDeliveryState{Version: 1, Records: map[string]systemDeliveryRecord{}}}
	if b, err := localstate.ReadAfterWrites(d.path); err == nil {
		if json.Unmarshal(b, &d.state) != nil || d.state.Version != 1 || d.state.Records == nil {
			return nil, errors.New("invalid system delivery log")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for id, record := range d.state.Records {
		if id == "" || (record.Outcome != "accepted" && record.Outcome != "rejected" && record.Outcome != "unknown") {
			return nil, errors.New("invalid system delivery receipt")
		}
	}
	if !d.state.InteractionsMigrated {
		// Preserve old accepted/uncertain identities, without guessing their
		// Runtime or replaying an operation whose original owner was not recorded.
		b, err := os.ReadFile(filepath.Join(root, "worker-interaction-notices.json"))
		if err == nil {
			var old struct {
				Version int
				States  map[string]string
			}
			if json.Unmarshal(b, &old) != nil || old.Version != 1 || old.States == nil {
				return nil, errors.New("invalid legacy interaction notice log")
			}
			for key, outcome := range old.States {
				sum := sha256.Sum256([]byte(key))
				id := fmt.Sprintf("worker-interaction-%x", sum[:])
				if _, exists := d.state.Records[id]; exists {
					continue
				}
				if outcome != "accepted" {
					outcome = "unknown"
				}
				d.state.Records[id] = systemDeliveryRecord{Outcome: outcome}
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		d.state.InteractionsMigrated = true
		if err := localstate.Write(d.path, d.state); err != nil {
			return nil, err
		}
	}
	return d, nil
}

func (d *systemDeliveryLog) record(id string, next systemDeliveryRecord) error {
	previous, exists := d.state.Records[id]
	d.state.Records[id] = next
	if err := localstate.Write(d.path, d.state); err != nil {
		if exists {
			d.state.Records[id] = previous
		} else {
			delete(d.state.Records, id)
		}
		return err
	}
	return nil
}

// Forget only callback IDs which the scheduler has durably settled. Worker
// request identities and all unresolved deliveries retain the existing journal.
func (r *Runtime) forgetCallbackDeliveries(ids []string) {
	d := r.deliveries
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	var removed map[string]systemDeliveryRecord
	for _, id := range ids {
		record := d.state.Records[id]
		if record.Source == api.SystemCallback && record.Outcome != "unknown" && record.Provider == r.provider {
			if removed == nil {
				removed = make(map[string]systemDeliveryRecord)
			}
			removed[id] = record
			delete(d.state.Records, id)
		}
	}
	if len(removed) != 0 && localstate.Write(d.path, d.state) != nil {
		for id, record := range removed {
			d.state.Records[id] = record
		}
	}
}

// ImportSystemReceipts migrates old producer delivery proofs once. Unknown is
// a no-replay fence, never evidence that an input was accepted.
func (r *Runtime) ImportSystemReceipts(receipts []api.Receipt) error {
	if r.deliveryErr != nil {
		return r.deliveryErr
	}
	d := r.deliveries
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, receipt := range receipts {
		if receipt.ID == "" {
			continue
		}
		if _, exists := d.state.Records[receipt.ID]; exists {
			continue
		}
		outcome := receipt.Outcome
		if outcome != "accepted" {
			outcome = "unknown"
		}
		if err := d.record(receipt.ID, systemDeliveryRecord{Outcome: outcome}); err != nil {
			return err
		}
	}
	return nil
}

// AcceptedSystemMessage keeps a receipt for another provider or request
// from suppressing a new user notification. Legacy imported receipts only
// carry the original host-generated ID.
func (r *Runtime) AcceptedSystemMessage(message api.SystemMessage) bool {
	if r.SystemReceipt(message.ID).Outcome != "accepted" {
		return false
	}
	r.deliveries.mu.Lock()
	record := r.deliveries.state.Records[message.ID]
	r.deliveries.mu.Unlock()
	return (record.Provider == "" || record.Provider == r.provider) &&
		(record.Source == "" || record.Source == message.Source) &&
		(record.Fingerprint == "" || api.SameSystemIntent(record.Fingerprint, message.Fingerprint()))
}

func (r *Runtime) SystemReceipt(id string) api.Receipt {
	unknown := api.Receipt{ID: id, Outcome: "unknown"}
	if r.deliveries == nil {
		return unknown
	}
	r.mu.Lock()
	engine, provider := r.engine, r.provider
	r.mu.Unlock()
	d := r.deliveries
	d.mu.Lock()
	old, exists := d.state.Records[id]
	d.mu.Unlock()
	if exists && old.Outcome != "unknown" {
		return api.Receipt{ID: id, Outcome: old.Outcome}
	}
	if old.Provider != "" && old.Provider != provider {
		return unknown
	}
	native, ok := engine.(api.SystemDelivery)
	if !ok {
		return unknown
	}
	receipt := native.SystemReceipt(id)
	if receipt.ID != id || receipt.Deferred || (receipt.Outcome != "accepted" && receipt.Outcome != "rejected") {
		return unknown
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	// Recheck after the native read; a concurrent terminal proof wins.
	current, exists := d.state.Records[id]
	if exists && current.Outcome != "unknown" {
		return api.Receipt{ID: id, Outcome: current.Outcome}
	}
	current.Outcome = receipt.Outcome
	if d.record(id, current) != nil {
		return unknown
	}
	return receipt
}

// SubmitSystem is the only host entry for unsolicited resident input. Producers
// call it without their native adapter locks. Tick uses the locked variant.
func (r *Runtime) SubmitSystem(ctx context.Context, message api.SystemMessage) (api.Receipt, error) {
	r.step.Lock()
	defer r.step.Unlock()
	return r.submitSystemLocked(ctx, message)
}

// SubmitSystemWhen checks whether the original request still needs a notice
// after the resident admission lock is acquired.
func (r *Runtime) SubmitSystemWhen(ctx context.Context, message api.SystemMessage, pending func() bool) (api.Receipt, error) {
	r.step.Lock()
	defer r.step.Unlock()
	return r.submitSystemBeforeLocked(ctx, message, time.Time{}, pending)
}

func (r *Runtime) submitSystemLocked(ctx context.Context, message api.SystemMessage) (api.Receipt, error) {
	return r.submitSystemBeforeLocked(ctx, message, time.Time{}, nil)
}

func (r *Runtime) submitSystemBeforeLocked(ctx context.Context, message api.SystemMessage, deadline time.Time, pending func() bool) (api.Receipt, error) {
	rejected := api.Receipt{ID: message.ID, Outcome: "rejected"}
	if !message.Valid() {
		return rejected, errors.New("invalid system message")
	}
	if r.deliveryErr != nil {
		// This attempt cannot dispatch. The persistent status and one diagnostic
		// expose the fault without emitting an error for every pending producer.
		rejected.Deferred = true
		return rejected, nil
	}
	fingerprint := message.Fingerprint()
	r.deliveries.mu.Lock()
	old := r.deliveries.state.Records[message.ID]
	r.deliveries.mu.Unlock()
	// Opaque pre-upgrade hashes cannot be compared with new facts. Keep
	// the existing ID/source fence and read its receipt without dispatch.
	if old.Source != "" && old.Source != message.Source || old.Fingerprint != "" && !api.SameSystemIntent(old.Fingerprint, fingerprint) {
		return rejected, errors.New("system message identity reused with different content")
	}
	// Reconciliation precedes admission: a busy/new context is not permission
	// to dispatch an uncertain original operation again.
	receipt := r.SystemReceipt(message.ID)
	d := r.deliveries
	d.mu.Lock()
	_, exists := d.state.Records[message.ID]
	d.mu.Unlock()
	if exists {
		return receipt, nil
	}
	rejected.Deferred = true
	if ctx.Err() != nil {
		return rejected, ctx.Err()
	}
	r.mu.Lock()
	stopped := r.stopped
	r.mu.Unlock()
	if stopped || r.paused || r.engine == nil || r.userWaiting.Load() > 0 {
		return rejected, nil
	}
	if r.legacyHandoff() && r.handoff != nil {
		if pending := r.handoff.pending(); pending.CallID != "" && pending.NewSession == "" {
			return rejected, nil
		}
	}
	if !r.engine.Snapshot().CanSend || !deadline.IsZero() && !r.now().Before(deadline) {
		return rejected, nil
	}
	native, ok := r.engine.(api.SystemDelivery)
	if !ok {
		return rejected, errors.New("runtime has no system input adapter")
	}
	if pending != nil && !pending() {
		return rejected, nil
	}
	// Never hold step waiting behind native renewal. Nothing has been
	// dispatched or journaled yet, so the producer can recheck the original
	// request on its next observation and retry with exactly the same ID.
	r.daily.mu.Lock()
	renewing := r.daily.flight != nil
	r.daily.mu.Unlock()
	if renewing || r.userWaiting.Load() != 0 {
		return rejected, nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if recorded, exists := d.state.Records[message.ID]; exists {
		return api.Receipt{ID: message.ID, Outcome: recorded.Outcome}, nil
	}
	original := systemDeliveryRecord{Source: message.Source, Provider: r.provider, Fingerprint: fingerprint, Outcome: "unknown"}
	if err := d.record(message.ID, original); err != nil {
		return rejected, err
	}
	var err error
	if !deadline.IsZero() && !r.now().Before(deadline) {
		// The intent is durable, but this process can prove no native call began.
		receipt = rejected
	} else {
		// Do not hold the log lock during native I/O or snapshot callbacks.
		d.mu.Unlock()
		receipt, err = native.SubmitSystem(api.WithSystemDispatchDeadline(ctx, deadline, r.now), message)
		d.mu.Lock()
	}
	// A native event can settle the original receipt while dispatch unwinds.
	// Its terminal proof must survive a late transport-unknown return.
	if settled := d.state.Records[message.ID]; settled.Outcome != "unknown" {
		return api.Receipt{ID: message.ID, Outcome: settled.Outcome}, nil
	}
	if receipt.ID != message.ID || (receipt.Outcome != "accepted" && receipt.Outcome != "rejected" && receipt.Outcome != "unknown") {
		return api.Receipt{ID: message.ID, Outcome: "unknown"}, errors.Join(err, errors.New("system receipt identity or outcome mismatch"))
	}
	if receipt.Outcome == "rejected" && receipt.Deferred {
		// The adapter attests that no native operation existed. A later eligible
		// attempt is safe; unknown and definitive rejections retain their identity.
		delete(d.state.Records, message.ID)
		if save := localstate.Write(d.path, d.state); save != nil {
			d.state.Records[message.ID] = original
			return api.Receipt{ID: message.ID, Outcome: "unknown"}, errors.Join(err, save)
		}
		return receipt, err
	}
	original.Outcome = receipt.Outcome
	if save := d.record(message.ID, original); save != nil {
		return api.Receipt{ID: message.ID, Outcome: "unknown"}, errors.Join(err, save)
	}
	return receipt, err
}
