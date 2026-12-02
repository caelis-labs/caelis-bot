//go:build darwin && cgo

package taskterminal

import (
	"context"
	"errors"
)

// Point uses AppKit desktop coordinates (origin at the lower left).
type Point struct{ X, Y float64 }

func (m *WindowManager) Place(ctx context.Context, id string, p Point) error {
	e, _, err := m.entryForInput(ctx, id)
	if err != nil {
		return err
	}
	shown := goalShown
	return e.controller.request(ctx, &shown, func(ctx context.Context, w ControlledWindow) error {
		if move, ok := w.(interface {
			Move(context.Context, Point) error
		}); ok {
			err := move.Move(ctx, p)
			if !errors.Is(err, ErrWindowUnsupported) {
				return err
			}
			return nil
		}
		return nil // Placement is optional; opening/foregrounding still succeeds.
	})
}
func (b *controlledBinding) Move(ctx context.Context, p Point) error {
	b.launcher.mu.Lock()
	defer b.launcher.mu.Unlock()
	if b.launcher.windows[b.id] != b.window {
		return ErrWindowIdentity
	}
	if move, ok := b.window.(interface {
		Move(context.Context, Point) error
	}); ok {
		return move.Move(ctx, p)
	}
	return ErrWindowUnsupported
}
