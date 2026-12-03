package bot

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/workerread"
)

type workerResultDeliveryTasks struct {
	compactTasks
	confirmed chan workerread.Proof
}

func (p workerResultDeliveryTasks) ReadTaskConversation(ctx context.Context, _ string) (api.TaskConversation, error) {
	messages := []api.TaskConversationMessage{{ID: "worker-final", Role: "assistant", Text: "Fixture final answer"}}
	read := workerread.FromContext(ctx)
	required := workerread.Delivered(messages)
	read.Collection = &workerread.Collection{Key: "fixture-owned-revision", Required: required}
	read.Confirm = func(proof workerread.Proof) { p.confirmed <- proof }
	return api.TaskConversation{Status: "completed", Messages: messages}, nil
}

type rejectToolResponse struct {
	io.Writer
}

func (w rejectToolResponse) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("Fixture final answer")) {
		return 0, io.ErrClosedPipe
	}
	return w.Writer.Write(p)
}

func TestPrivateBridgeConfirmsWorkerResultAfterStdioWrite(t *testing.T) {
	const request = `{"jsonrpc":"2.0","id":1,"method":"initialize"}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"bot_tasks","arguments":{"request":{"type":"read","task":"owned"}}}}
`
	for _, delivered := range []bool{true, false} {
		t.Run(fmt.Sprintf("delivered=%t", delivered), func(t *testing.T) {
			r, _, _ := fixture(t)
			confirmed := make(chan workerread.Proof, 1)
			if err := r.ConfigureTasks(&workerResultDeliveryTasks{confirmed: confirmed}, nil); err != nil {
				t.Fatal(err)
			}
			b, err := Serve(r)
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			env := b.Config("fixture").Env
			var out bytes.Buffer
			var writer io.Writer = &out
			if !delivered {
				writer = rejectToolResponse{writer}
			}
			err = runStdio(strings.NewReader(request), writer, func(key string) string { return env[key] })
			if !delivered {
				if !errors.Is(err, io.ErrClosedPipe) {
					t.Fatal("fixture did not interrupt the result write", err)
				}
				b.Close()
				if len(confirmed) != 0 {
					t.Fatal("interrupted result was acknowledged")
				}
				return
			}
			if err != nil || !strings.Contains(out.String(), "Fixture final answer") || strings.Contains(out.String(), "awaitDelivery") {
				t.Fatal("MCP result was not delivered unchanged", err)
			}
			select {
			case proof := <-confirmed:
				if len(proof) != 1 || proof["worker-final"] == "" {
					t.Fatal("incorrect delivery proof")
				}
			case <-time.After(3 * time.Second):
				t.Fatal("successful stdio delivery was not acknowledged")
			}
		})
	}
}

func TestWorkerResultChunkDeliveryCoversEveryByte(t *testing.T) {
	var deliveries workerResultDeliveries
	key := workerResultDeliveryKey{task: "original-task", observation: "owner-thread-revision"}
	first := workerread.Proof{"first": "first-digest"}
	second := workerread.Proof{"second": "second-digest"}
	required := workerread.Proof{"first": first["first"], "second": second["second"]}
	now := time.Now()
	if got := deliveries.record(key, required, first, resultDeliveryChunk{}, now); got != nil {
		t.Fatal("first page alone covered the collection")
	}
	// Two bridge goroutines may report the end and the beginning before the middle.
	for _, span := range []resultByteRange{{8, 12}, {0, 4}, {0, 4}} {
		if got := deliveries.record(key, required, second, resultDeliveryChunk{digest: "page", span: span, total: 12}, now); got != nil {
			t.Fatal("acknowledged a result while its page still had a gap")
		}
	}
	if got := deliveries.record(key, required, second, resultDeliveryChunk{digest: "page", span: resultByteRange{4, 8}, total: 12}, now); !required.CoveredBy(got) {
		t.Fatal("did not acknowledge a complete lossless collection")
	}
}
