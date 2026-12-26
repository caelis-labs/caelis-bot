package localstate

import "context"

// HoldWriterForTest blocks admission at the same per-document gate as Write.
// It exists only in the test binary; no filesystem delay or product hook.
func HoldWriterForTest(path string) func() {
	gate, err := acquireWriter(context.Background(), path)
	if err != nil {
		panic(err)
	}
	return gate.release
}
