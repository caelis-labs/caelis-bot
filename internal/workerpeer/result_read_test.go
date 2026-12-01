package workerpeer

import (
	"context"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/workerread"
)

func TestResultReadReceiptUsesOriginalGrantTaskAndPhaseOnce(t *testing.T) {
	s := &Server{
		state: registry{
			Grants:   map[string]grant{"source-a": {Peer: "source-a", Hash: "hash-a"}, "source-b": {Peer: "source-b", Hash: "hash-b"}},
			Bindings: map[string]map[string]string{"source-a": {"task-a": "codex", "task-b": "codex"}, "source-b": {"task-a": "codex"}},
		},
		owners: map[string]Owner{"source-a\x00codex": &fixtureOwner{}, "source-b\x00codex": &fixtureOwner{}},
	}
	auth := func(peer, hash string) context.Context {
		return context.WithValue(t.Context(), authenticatedGrantKey{}, authenticatedGrant{Peer: peer, Hash: hash})
	}
	source := auth("source-a", "hash-a")
	request := Request{ID: "task-a", Runtime: "codex"}
	read := &workerread.Scope{}
	request.ResultReceipt = s.keepResultRead(source, "source-a", request, read)
	if request.ResultReceipt == "" {
		t.Fatal("original state read got no receipt")
	}
	if s.takeResultRead(source, "source-a", request, true) != nil {
		t.Fatal("state receipt could confirm results without reading history")
	}
	if s.takeResultRead(auth("source-b", "hash-b"), "source-b", request, false) != nil {
		t.Fatal("another grant used the receipt for a same-ID task")
	}
	wrongTask := request
	wrongTask.ID = "task-b"
	if s.takeResultRead(source, "source-a", wrongTask, false) != nil {
		t.Fatal("receipt moved to another task under the same grant")
	}
	if s.takeResultRead(source, "source-a", request, false) != read || s.takeResultRead(source, "source-a", request, false) != nil {
		t.Fatal("original state receipt was not single-use")
	}

	calls := 0
	read.Confirm = func(workerread.Proof) { calls++ }
	request.Action = ResultReceived
	request.DeliveredResults = workerread.Proof{"fixture": "fixture"}
	request.ResultReceipt = s.keepResultRead(source, "source-a", request, read)
	s.dispatch(source, "source-a", request)
	s.dispatch(source, "source-a", request)
	if calls != 1 {
		t.Fatal("confirmation receipt must be consumed exactly once", calls)
	}

	request.ResultReceipt = s.keepResultRead(source, "source-a", request, read)
	s.state.Grants["source-a"] = grant{Peer: "source-a", Hash: "replacement"}
	s.dispatch(auth("source-a", "replacement"), "source-a", request)
	s.dispatch(source, "source-a", request)
	if calls != 1 {
		t.Fatal("a receipt survived grant replacement")
	}

	newSource := auth("source-a", "replacement")
	request.ResultReceipt = s.keepResultRead(newSource, "source-a", request, read)
	stale := s.resultReads[request.ResultReceipt]
	stale.expires = time.Now().Add(-time.Second)
	s.resultReads[request.ResultReceipt] = stale
	s.dispatch(newSource, "source-a", request)
	if calls != 1 {
		t.Fatal("expired receipt was accepted")
	}
}
