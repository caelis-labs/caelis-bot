package bot

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/workerread"
)

type workerResultDeliveryKey struct {
	task, observation string
}

type workerResultDelivery struct {
	expires   time.Time
	delivered workerread.Proof
	chunks    map[string][]resultByteRange
}

type workerResultDeliveries struct {
	mu    sync.Mutex
	reads map[workerResultDeliveryKey]*workerResultDelivery
}

const (
	resultDeliveryLifetime = 10 * time.Minute
	resultDeliveryLimit    = 64
)

func (r *Runtime) workerResultValue(ctx context.Context, task string, read *workerread.Scope, messages []api.TaskConversationMessage, out api.ToolResult) api.ToolResult {
	if out.IsError || ctx.Err() != nil || read.Confirm == nil {
		return out
	}
	proof := workerread.Delivered(messages)
	data, _ := out.StructuredContent["data"].(map[string]any)
	chunked := data["encoding"] == "json-chunk"
	collection := read.Collection
	if collection == nil {
		// A previous-version peer can only qualify a single unchunked reply.
		if !chunked && len(proof) > 0 {
			out.OnDelivery = onceDelivery(func() { read.Confirm(proof) })
		}
		return out
	}
	for id, digest := range proof {
		if collection.Required[id] != digest {
			delete(proof, id)
		}
	}
	if len(proof) == 0 {
		return out
	}
	chunk, ok := deliveryChunk(data)
	if !ok {
		return out
	}
	if !chunked && collection.Required.CoveredBy(proof) {
		out.OnDelivery = onceDelivery(func() { read.Confirm(proof) })
		return out
	}
	key := workerResultDeliveryKey{task: task, observation: collection.Key}
	out.OnDelivery = onceDelivery(func() {
		if delivered := r.resultDeliveries.record(key, collection.Required, proof, chunk, r.now()); delivered != nil {
			read.Confirm(delivered)
		}
	})
	return out
}

func deliveryChunk(data map[string]any) (resultDeliveryChunk, bool) {
	chunked := data["encoding"] == "json-chunk"
	var chunk resultDeliveryChunk
	if chunked {
		offset, validOffset := data["offset"].(int)
		total, validTotal := data["totalBytes"].(int)
		end := offset + len(str(data, "json"))
		if !validOffset || !validTotal || offset < 0 || end <= offset || end > total || str(data, "sha256") == "" {
			return resultDeliveryChunk{}, false
		}
		chunk = resultDeliveryChunk{digest: str(data, "sha256"), span: resultByteRange{start: offset, end: end}, total: total}
	}
	return chunk, true
}

// Native result consumption can require only specific assistant messages.
// A task report needs the whole ordered result, including failed turns
// with no assistant message. Track those acknowledgments independently.
func (r *Runtime) taskReportValue(ctx context.Context, task string, read *workerread.Scope, offset, count, total int, out api.ToolResult) api.ToolResult {
	if out.IsError || ctx.Err() != nil || read.ConfirmReport == nil || read.ResultFingerprint == "" || count == 0 {
		return out
	}
	data, _ := out.StructuredContent["data"].(map[string]any)
	chunk, ok := deliveryChunk(data)
	if !ok {
		return out
	}
	page := resultDeliveryChunk{digest: "messages", span: resultByteRange{offset, offset + count}, total: total}
	key := workerResultDeliveryKey{task: task, observation: read.ResultFingerprint}
	confirm := read.ConfirmReport
	prior := out.OnDelivery
	out.OnDelivery = onceDelivery(func() {
		if prior != nil {
			prior(true)
		}
		if chunk.digest == "" && count == total || r.reportDeliveries.collect(key, chunk, r.now(), func(d *workerResultDelivery) bool {
			return d.completeChunkPage(page)
		}) {
			confirm()
		}
	})
	return out
}

func onceDelivery(confirm func()) func(bool) {
	var once sync.Once
	return func(delivered bool) {
		once.Do(func() {
			if delivered {
				confirm()
			}
		})
	}
}

type resultDeliveryChunk struct {
	digest string
	span   resultByteRange
	total  int
}

type resultByteRange struct {
	start, end int
}

func (d *workerResultDeliveries) record(key workerResultDeliveryKey, required, proof workerread.Proof, chunk resultDeliveryChunk, now time.Time) workerread.Proof {
	var result workerread.Proof
	d.collect(key, chunk, now, func(read *workerResultDelivery) bool {
		for id, digest := range proof {
			read.delivered[id] = digest
		}
		if !required.CoveredBy(read.delivered) {
			return false
		}
		result = read.delivered
		return true
	})
	return result
}

func (d *workerResultDeliveries) collect(key workerResultDeliveryKey, chunk resultDeliveryChunk, now time.Time, complete func(*workerResultDelivery) bool) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	for k, read := range d.reads {
		if !now.Before(read.expires) {
			delete(d.reads, k)
		}
	}
	read := d.reads[key]
	if read == nil {
		if len(d.reads) >= resultDeliveryLimit {
			return false
		}
		if d.reads == nil {
			d.reads = make(map[workerResultDeliveryKey]*workerResultDelivery)
		}
		read = &workerResultDelivery{expires: now.Add(resultDeliveryLifetime), delivered: workerread.Proof{}, chunks: make(map[string][]resultByteRange)}
		d.reads[key] = read
	}
	if chunk.digest != "" && !read.completeChunkPage(chunk) {
		return false
	}
	if !complete(read) {
		return false
	}
	delete(d.reads, key)
	return true
}

// Stdio sends replies in order. Their delivery callbacks arrive on separate
// bridge connections and may be processed out of order.
func (read *workerResultDelivery) completeChunkPage(chunk resultDeliveryChunk) bool {
	spans, exists := read.chunks[chunk.digest]
	if !exists && len(read.chunks) >= resultDeliveryLimit {
		return false
	}
	spans = append(spans, chunk.span)
	slices.SortFunc(spans, func(a, b resultByteRange) int { return a.start - b.start })
	merged := spans[:0]
	for _, span := range spans {
		if end := len(merged); end > 0 && span.start <= merged[end-1].end {
			merged[end-1].end = max(merged[end-1].end, span.end)
		} else {
			merged = append(merged, span)
		}
	}
	if len(merged) == 1 && merged[0] == (resultByteRange{start: 0, end: chunk.total}) {
		delete(read.chunks, chunk.digest)
		return true
	}
	if len(merged) > resultDeliveryLimit {
		delete(read.chunks, chunk.digest)
	} else {
		read.chunks[chunk.digest] = merged
	}
	return false
}
