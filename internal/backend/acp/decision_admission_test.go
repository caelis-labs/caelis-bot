package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	wire "github.com/caelis-labs/acp-go-sdk"
	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type retainedDecisionFixture struct {
	engine *Engine
	taskID string
}

func (f retainedDecisionFixture) DecideRetainedApproval(ctx context.Context, d api.Decision) (bool, error) {
	return true, f.engine.DecideWork(ctx, api.WorkDecision{
		TaskID: f.taskID, RequestID: api.WorkDecisionRequestID(f.taskID, d), Decision: d,
	})
}

type decisionWriteCounter struct {
	io.WriteCloser
	writes      int
	transmitted chan struct{}
	finishWrite chan struct{}
}

func (w *decisionWriteCounter) Write(p []byte) (int, error) {
	w.writes++
	n, err := w.WriteCloser.Write(p)
	if w.writes == 1 && err == nil && w.transmitted != nil {
		close(w.transmitted)
		<-w.finishWrite
	}
	return n, err
}

func TestACPPartialDecisionWriteDoesNotBlockRuntimeSwitch(t *testing.T) {
	for _, name := range []string{"drained", "drained-disconnect", "disconnected"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				turn := &turn{id: "turn", request: "prompt", done: make(chan struct{})}
				s := &session{active: turn, savedSession: savedSession{
					Task: api.Task{ID: "worker"}, LastReceipt: api.Receipt{Outcome: "accepted"}, Operations: map[string]operation{},
				}}
				e := &Engine{workers: map[string]*session{s.Task.ID: s}, changed: make(chan struct{})}
				c := &connection{engine: e, session: s, id: "fixture-session"}
				peerOutput, peerInput := io.Pipe()
				response, output := io.Pipe()
				writer := &decisionWriteCounter{WriteCloser: output}
				releaseWrite := func() {}
				if name == "drained-disconnect" {
					writer.transmitted = make(chan struct{})
					writer.finishWrite = make(chan struct{})
					releaseWrite = sync.OnceFunc(func() { close(writer.finishWrite) })
				}
				rpc, err := wire.NewUnstartedConnection(func(ctx context.Context, _ string, raw json.RawMessage) (any, *wire.RequestError) {
					return stableCallback(ctx, raw, func(ctx context.Context, in wire.RequestPermissionRequest) (wire.RequestPermissionResponse, error) {
						return c.requestPermission(ctx, in, raw)
					})
				}, writer, peerOutput, wire.ConnectionOptions{})
				if err != nil {
					t.Fatal(err)
				}
				defer func() {
					releaseWrite()
					_ = response.Close()
					_ = rpc.Close()
					_ = rpc.Wait(context.Background())
				}()
				c.rpc, s.connection = rpc, c
				rpc.Start()
				if _, err := io.WriteString(peerInput, `{"jsonrpc":"2.0","id":"native-request","method":"session/request_permission","params":`+fixtureCommandPermission+`}`+"\n"); err != nil {
					t.Fatal(err)
				}
				card := waitFor(t, e, func(v api.Snapshot) bool { return len(v.Approvals) == 1 }).Approvals[0]
				decision := api.Decision{ID: card.ID, Choice: "fixture-reject"}
				work := api.WorkDecision{TaskID: s.Task.ID, RequestID: api.WorkDecisionRequestID(s.Task.ID, decision), Decision: decision}
				query := api.WorkOperationQuery{TaskID: work.TaskID, RequestID: work.RequestID, Kind: "decision", Fingerprint: api.WorkFingerprint(work)}
				checkReceipt := func(want string) {
					t.Helper()
					receipt, err := e.ReadWorkOperation(t.Context(), query)
					if err != nil || receipt.Outcome != want {
						t.Fatalf("original receipt = %+v, %v, want %q", receipt, err, want)
					}
				}
				service := backend.NewService(e, nil, nil, nil, nil)
				service.ConfigureWorkerInteractions(retainedDecisionFixture{engine: e, taskID: s.Task.ID})
				result := make(chan error, 1)
				go func() { result <- backend.DecideWorkerApproval(t.Context(), service, decision) }()

				// Keep the peer connected with only the first byte consumed.
				var prefix [1]byte
				if _, err := io.ReadFull(response, prefix[:]); err != nil {
					t.Fatal(err)
				}
				e.settle(s, turn, wire.StopReasonEndTurn, nil, false)
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				replacement := &Engine{}
				if err := service.CommitRuntime(ctx, backend.RuntimeBinding{Engine: replacement}, false, func() error { return nil }, nil, nil); err != nil {
					t.Fatalf("Runtime switch held by a partial decision write: %v", err)
				}
				if service.CurrentRuntimeBinding().Engine != replacement || rpc.Err() != nil {
					t.Fatalf("replacement or original peer unavailable: %v", rpc.Err())
				}
				checkReceipt("unknown")
				if err := e.DecideWork(t.Context(), work); err == nil {
					t.Fatal("partial write was accepted on retry")
				}

				want := "unknown"
				if name != "disconnected" {
					// One response frame is written. It remains owned by the old Runtime.
					tail, err := bufio.NewReader(response).ReadBytes('\n')
					if err != nil {
						t.Fatal(err)
					}
					var frame struct {
						ID     string
						Result wire.RequestPermissionResponse
					}
					if err := json.Unmarshal(append(prefix[:], tail...), &frame); err != nil || frame.ID != "native-request" ||
						frame.Result.Outcome.Selected == nil || frame.Result.Outcome.Selected.OptionId != "fixture-reject" {
						t.Fatalf("original response = %+v, %v", frame, err)
					}
					if name == "drained-disconnect" {
						// The peer read the complete response, then closed before
						// the local writer could publish its successful receipt.
						<-writer.transmitted
						_ = rpc.Close()
						synctest.Wait()
						select {
						case err := <-result:
							t.Fatalf("decision returned before the original write receipt: %v", err)
						default:
						}
						releaseWrite()
					}
					want = "accepted"
				} else {
					_ = response.Close()
				}
				if err := <-result; (err == nil) != (want == "accepted") {
					t.Fatalf("decision result = %v, want %s", err, want)
				}
				checkReceipt(want)
				if err := e.DecideWork(t.Context(), work); (err == nil) != (want == "accepted") {
					t.Fatalf("retry of original decision = %v, want %s", err, want)
				}
				synctest.Wait()
				if writer.writes != 1 {
					t.Fatalf("response writes = %d, want 1", writer.writes)
				}
			})
		})
	}
}
