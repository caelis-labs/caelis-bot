package api

import "errors"

// SetupBlockedError is a classified refusal before any setup effect. It may be
// returned in a Web receipt without exposing a native error or an OAuth payload.
type SetupBlockedError struct{ Code, Message string }

func (e *SetupBlockedError) Error() string { return e.Message }

// ActionRejectedError certifies that the owning boundary refused an action
// before dispatching any effect. An ambiguous transport or write failure cannot certify refusal.
type ActionRejectedError struct{ Code string }

func (e *ActionRejectedError) Error() string { return e.Code }

// ErrChannelRemovalUnconfirmed leaves the visible removal pending until its
// checkpoint is confirmed. Credential cleanup has not been dispatched.
var ErrChannelRemovalUnconfirmed = errors.New("channel_removal_unconfirmed")
