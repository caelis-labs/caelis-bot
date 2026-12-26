package app

import (
	"context"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// Local feature assembly is retried independently of native surfaces and the
// Runtime observer. Existing identities/ledgers are reopened, never replaced.
func (a *Application) StartBackground() {
	if err := a.startWorkerPeer(); err != nil && a.host.ReportError != nil {
		a.host.ReportError(err)
	}
	a.mu.Lock()
	if a.startupCancel != nil || a.closed {
		a.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.startupCancel = cancel
	// Once per launch, outside the recovery loop. No scheduled refresh.
	if a.HasRuntimeChoice() {
		a.workers.Go(func() { a.setup.warmModels(ctx) })
	}
	a.workers.Go(func() {
		var nextConnect time.Time
		for ctx.Err() == nil {
			var err error
			nextConnect, err = a.recoverFeatures(ctx, nextConnect)
			if err != nil && a.host.ReportError != nil && !a.updateInProgress() {
				a.host.ReportError(err)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
			}
		}
	})
	a.mu.Unlock()
}

// Only a successfully bound resident may initiate a connection. Start owns
// the first attempt. Further probes respect the adapter's recovery budget.
func (a *Application) recoverFeatures(ctx context.Context, nextConnect time.Time) (time.Time, error) {
	if ctx.Err() != nil || a.updateInProgress() {
		return nextConnect, nil
	}
	if a.Telegram != nil {
		a.Telegram.Start()
	}
	if a.Weixin != nil {
		a.Weixin.Start()
	}
	if !a.HasRuntimeChoice() {
		return nextConnect, a.PreparePersonal()
	}
	a.mu.Lock()
	started := a.started
	a.mu.Unlock()
	if err := a.Start(); err != nil {
		return nextConnect, err
	}
	const interval = 30 * time.Second
	if !started {
		return time.Now().Add(interval), nil
	}
	if time.Now().Before(nextConnect) {
		return nextConnect, nil
	}
	state := a.Backend.RecoveryState()
	if state.Supervised || state.Automatic || state.InProgress ||
		(!state.Manual && a.currentEngine().Snapshot().Connection != "offline") {
		return nextConnect, nil
	}
	work, cancel := context.WithTimeout(ctx, interval)
	defer cancel()
	nextConnect = time.Now().Add(interval)
	_ = a.Backend.Connect(work)
	return nextConnect, nil
}

// RequestReconnectProbe delivers a wake edge only to the current Runtime.
func (a *Application) RequestReconnectProbe() {
	a.mu.Lock()
	resident := a.companion
	a.mu.Unlock()
	if resident != nil {
		resident.RequestTick()
	}
	if probe, ok := a.currentEngine().(api.ReconnectProbe); ok {
		probe.RequestReconnectProbe()
	}
}
