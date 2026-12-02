package api

import "time"

const ShellObservationTimeout = 24 * time.Second

type ShellObservationFailure uint8

const (
	ShellUnavailable ShellObservationFailure = iota + 1
	ShellNotStarted
	ShellRequestRejected
	ShellProcessFailed
)

// ShellObservationError carries only confirmed, safe facts from the Shell
// adapter. It never carries process output or a transport error.
type ShellObservationError struct {
	Failure  ShellObservationFailure
	ExitCode int // meaningful only for ShellProcessFailed
}

func (ShellObservationError) ConfirmedFailure() bool { return true }

func (e ShellObservationError) Error() string {
	switch e.Failure {
	case ShellUnavailable:
		return "The local Core does not offer Notebook Shell observation."
	case ShellNotStarted:
		return "The Notebook Shell request ended before execution."
	case ShellRequestRejected:
		return "The local Core rejected the Notebook Shell request."
	case ShellProcessFailed:
		return "The Notebook Shell command returned a nonzero exit code."
	default:
		return "Notebook Shell collection failed."
	}
}
