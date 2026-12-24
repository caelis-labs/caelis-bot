package weixin

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/replyroute"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

const (
	approvalPriority = iota
	questionPriority
	resultPriority
	progressPriority
)
const ordinaryDelay = 30 * time.Second
const progressDivider = "\n\n——\n\n"
const turnReplyDivider = "\n\n────────\n\n"

// This is a delivery spool, not conversation or execution state. Original IM
// IDs, native interaction handles and the existing Outputs receipts remain the
// authorities. Frozen parts make restart, batching and partial sends idempotent.
type queuedDelivery struct {
	Route           replyroute.Token    `json:"route,omitzero"`
	Key             string              `json:"key"`
	Members         []string            `json:"members,omitempty"`
	Body            string              `json:"body,omitempty"`
	Payload         string              `json:"payload,omitempty"` // checkpoint only
	Projection      *deliveryProjection `json:"projection,omitempty"`
	Projected       bool                `json:"projected,omitempty"`
	BodyExcerpt     bool                `json:"bodyExcerpt,omitempty"`
	Parts           []string            `json:"parts,omitempty"`
	Priority        int                 `json:"priority"`
	InputID         string              `json:"inputId"`
	At              int64               `json:"at"`
	PublishedAt     int64               `json:"publishedAt,omitempty"` // original IM publication, in microseconds
	PromptAt        int64               `json:"promptAt,omitempty"`    // native prompt's IM order, in microseconds
	Held            bool                `json:"held,omitempty"`
	ApprovalID      string              `json:"approvalId,omitempty"`
	NoticeFor       string              `json:"noticeFor,omitempty"` // legacy standalone hint
	DesktopNotified bool                `json:"desktopNotified,omitempty"`
	DesktopFiles    []string            `json:"desktopFiles,omitempty"`
	QuestionID      string              `json:"questionId,omitempty"`
	QuestionBinding string              `json:"questionBinding,omitempty"`
	QuestionFields  []string            `json:"questionFields,omitzero"`
	WaitForQuestion bool                `json:"waitForQuestion,omitempty"`
	Artifact        *api.Artifact       `json:"artifact,omitempty"`
	TurnKey         string              `json:"turnKey,omitempty"`
	TaskCard        bool                `json:"taskCard,omitempty"`
}
type deliveryObservation struct {
	Digest   string `json:"digest"`
	Ready    bool   `json:"ready,omitempty"`
	Priority int    `json:"priority,omitempty"`
	PromptAt int64  `json:"promptAt,omitempty"`
}
type deliverySchedule struct {
	NotePolicy       int                            `json:"notePolicy,omitempty"`
	Initialized      bool                           `json:"initialized,omitempty"`
	StartAt          int64                          `json:"startAt,omitempty"`
	WindowID         string                         `json:"windowId,omitempty"`
	PausedWindow     string                         `json:"pausedWindow,omitempty"`
	Seen             map[string]deliveryObservation `json:"seen,omitempty"`
	Queue            []queuedDelivery               `json:"queue,omitempty"`
	LastSent         int64                          `json:"lastSent,omitempty"`
	Phase            string                         `json:"phase,omitempty"`
	WorkerSignals    map[string]string              `json:"workerSignals,omitempty"`
	DeliveredPrompts map[string]deliveredPrompt     `json:"deliveredPrompts,omitzero"`
}

func (b *Bridge) now() time.Time {
	if b.host.Now != nil {
		return b.host.Now()
	}
	return time.Now()
}

func (b *Bridge) output(ctx context.Context, p *protocol) {
	b.deliveryMu.Lock()
	defer b.deliveryMu.Unlock()
	if b.host.Snapshot == nil {
		return
	}
	snapshot := b.host.Snapshot()
	b.ObserveTurn(snapshot) // classification only; never source-channel routing
	workers, workersKnown := []api.WorkState(nil), b.host.WorkStates != nil
	if workersKnown {
		workers = b.host.WorkStates()
	}
	b.observeInteractions(snapshot)
	b.observeDelivery(snapshot)
	b.observeNotices()
	b.mu.Lock()
	urgent := b.deliverySignalsLocked(snapshot, workers)
	b.rotateDeliveriesLocked()
	b.coalesceSameTurnLocked()
	b.retireStaleRepliesLocked()
	blocked := b.closed || b.updating || b.issue == "auth_expired" || b.issue == "storage" || b.state.PauseUntil > b.now().UnixMilli()
	err := b.saveLocked()
	b.mu.Unlock()
	if blocked || err != nil || p == nil || (snapshot.Connection != "ready" && snapshot.Connection != "connected") {
		return
	}
	projectionCtx, cancelProjection := context.WithTimeout(ctx, textchannel.CardProjectionBudget)
	defer cancelProjection()
	// Re-select after every part. A new P0/P1 can preempt any not-yet-reserved
	// lower-priority part. An HTTP request already reserved retains its receipt.
	for n := 0; n < windowSendLimit && ctx.Err() == nil; n++ {
		current := b.host.Snapshot()
		b.observeInteractions(current)
		b.mu.Lock()
		b.rotateDeliveriesLocked()
		b.coalesceSameTurnLocked()
		b.retireStaleRepliesLocked()
		index := b.nextDeliveryLocked()
		if index < 0 || b.remainingLocked(true) == 0 {
			b.holdMissedResultsLocked()
			_ = b.saveLocked()
			b.mu.Unlock()
			return
		}
		candidate := b.state.Delivery.Queue[index]
		if candidate.Priority >= resultPriority && !b.deliveryDueLocked(candidate, snapshot, workers, workersKnown, urgent) {
			b.mu.Unlock()
			return
		}
		// Low-value output cannot consume the final slot; normal progress also has
		// a per-window cap. P0/P1 may use the last slot when user action is needed.
		critical := candidate.Priority <= resultPriority
		if b.remainingLocked(critical) == 0 || candidate.Priority == progressPriority && b.remainingProgressLocked() == 0 {
			b.mu.Unlock()
			return
		}
		selectedKey := candidate.Key
		if len(candidate.Members) > 0 {
			selectedKey = candidate.Members[0]
		}
		if !b.projectQueueLocked(projectionCtx, index) {
			b.mu.Unlock()
			if projectionCtx.Err() != nil {
				return
			}
			continue
		}
		if ctx.Err() != nil {
			b.mu.Unlock()
			return
		}
		b.coalesceSameTurnLocked()
		index = b.deliveryIndexLocked(selectedKey)
		if index < 0 {
			_ = b.saveLocked()
			b.mu.Unlock()
			return
		}
		candidate = b.state.Delivery.Queue[index]
		if candidate.Priority >= resultPriority && !b.deliveryDueLocked(candidate, snapshot, workers, workersKnown, urgent) {
			_ = b.saveLocked()
			b.mu.Unlock()
			return
		}
		candidate = b.freezeDeliveryLocked(index)
		scope := replyScope{
			inputID: b.state.Window.InputID, ownerID: b.state.OwnerID, botID: b.state.BotID, deliveryKey: candidate.Key,
			questionBinding: candidate.QuestionBinding, questionFields: candidate.QuestionFields,
		}
		err := b.saveLocked()
		b.mu.Unlock()
		if err != nil {
			return
		}
		sendCtx := context.WithValue(ctx, replyScopeKey{}, scope)
		if !b.deliveryActionCurrent(candidate, current) {
			// Re-read the ledger and publication on the next selection. A card
			// can become temporarily unavailable after the queue was selected.
			if candidate.QuestionID == "" {
				b.finishDelivery(candidate.Key, "obsolete")
			}
			continue
		}
		if candidate.Artifact != nil {
			if textchannel.IsCardArtifact(*candidate.Artifact) {
				b.finishDelivery(candidate.Key, "obsolete")
				continue
			}
			b.mu.Lock()
			file, ready := b.preparedFiles[candidate.Key]
			fileState := b.state.Outputs[candidate.Key].State
			b.mu.Unlock()
			if fileState != "" && fileState != "pending" && fileState != "preparing" {
				b.finishDelivery(candidate.Key, fileState)
				continue
			}
			if !ready {
				b.scheduleArtifact(sendCtx, p, candidate.TurnKey, *candidate.Artifact)
				return
			}
			b.sendFileOne(sendCtx, p, candidate.Key, file)
			b.mu.Lock()
			state := b.state.Outputs[candidate.Key].State
			b.mu.Unlock()
			if state == "accepted" || state == "unknown" || state == "rejected" {
				b.finishDelivery(candidate.Key, state)
				continue
			}
			return
		}
		// A preview has its own HTTP identity. It never advances original body
		// parts or completes the members of a combined delivery.
		if preview, handled := b.deliveryPreview(candidate); handled {
			if preview != "" {
				_, state := b.sendOnePolicy(sendCtx, p, candidate.Key+":preview", preview, critical, candidate.Priority == progressPriority, candidate.note(true))
				if state == "superseded" {
					continue
				}
				if state != "accepted" && state != "unknown" && state != "rejected" {
					return
				}
			}
			b.holdDelivery(candidate.Key)
			continue
		}
		part, key, terminal := b.nextDeliveryPart(candidate)
		if terminal != "" {
			b.finishDelivery(candidate.Key, terminal)
			continue
		}
		if part == "" {
			return
		}
		// A native card must fit completely in the remaining local allowance.
		// Do not spend a slot on a title while stranding its original operations.
		if candidate.Priority <= questionPriority && !b.cardFits(candidate) {
			b.holdDelivery(candidate.Key)
			continue
		}
		var note deliveryNote
		if b.lastDeliveryPart(candidate, key) {
			note = candidate.note(false)
		}
		_, state := b.sendOnePolicy(sendCtx, p, key, part, critical, candidate.Priority == progressPriority, note)
		switch state {
		case "accepted":
			_, _, terminal = b.nextDeliveryPart(candidate)
			if terminal != "" {
				b.finishDelivery(candidate.Key, terminal)
			}
		case "unknown", "rejected":
			b.finishDelivery(candidate.Key, state)
		case "superseded":
			continue // fresh authority/window won admission before an HTTP intent
		default:
			return
		}
		// Only one ordinary batch per observation. Interactions and a continuation
		// of an already-started long reply remain eligible in the next selection.
		urgent = false
	}
}

func (b *Bridge) rotateDeliveriesLocked() {
	b.retireSwitchedDeliveriesLocked()
	d := &b.state.Delivery
	if d.WindowID == b.state.Window.InputID {
		return
	}
	keep := make([]queuedDelivery, 0, len(d.Queue))
	frozen := false
	for _, q := range d.Queue {
		if q.InputID == b.state.Window.InputID {
			keep = append(keep, q)
			continue
		}
		if !b.replyCurrentLocked(q) {
			// A route can be fenced while the Weixin input window rotates.
			// Revisit the original queue after the route becomes authoritative.
			frozen = true
			keep = append(keep, q)
			continue
		}
		if q.Priority == progressPriority {
			if len(q.Parts) > 0 && b.deliveryAttemptedLocked(q.Key) {
				q.Held, q.InputID = true, b.state.Window.InputID
				keep = append(keep, q) // keep frozen original part identities for /r
				continue
			}
			if target, paired := b.pendingSameTurnProjectionTargetLocked(q); paired {
				if target.Held || target.InputID == d.PausedWindow {
					q.Held = true
				}
				q.InputID = b.state.Window.InputID
				keep = append(keep, q)
				continue
			}
			delete(b.preparedFiles, q.Key)
			if q.Artifact != nil {
				if old := b.state.Outputs[q.Key]; old.Attempts == 0 {
					old.State, old.Reason = "deferred", "new_input"
					old.ArtifactID, old.FileName, old.FileTurnKey, old.FileInputID = q.Artifact.ID, q.Artifact.Name, q.TurnKey, q.InputID
					b.state.FileIssue = "file_deferred"
					b.state.Outputs[q.Key] = old
				}
			} else {
				b.retireTextLocked(q, "new_input")
			}
			continue
		}
		if q.Priority == resultPriority && q.InputID == d.PausedWindow {
			q.Held = true
		}
		if q.Priority <= questionPriority {
			q.Held = false
		}
		q.InputID = b.state.Window.InputID
		keep = append(keep, q)
	}
	d.Queue = keep
	if !frozen {
		d.WindowID = b.state.Window.InputID
	}
}

func (b *Bridge) holdMissedResultsLocked() {
	if b.remainingLocked(true) != 0 {
		return
	}
	for i := range b.state.Delivery.Queue {
		if b.state.Delivery.Queue[i].Priority == resultPriority {
			b.state.Delivery.Queue[i].Held = true
		}
	}
	for i := range b.state.Delivery.Queue {
		if target, paired := b.pendingSameTurnProjectionTargetLocked(b.state.Delivery.Queue[i]); paired && target.Held {
			b.state.Delivery.Queue[i].Held = true
		}
	}
	b.state.Delivery.PausedWindow = b.state.Window.InputID
}

func (b *Bridge) nextDeliveryLocked() int {
	index := -1
	for i, q := range b.state.Delivery.Queue {
		if q.Held || q.WaitForQuestion || !b.replyCurrentLocked(q) {
			continue
		}
		if index < 0 || q.Priority < b.state.Delivery.Queue[index].Priority {
			index = i
		}
	}
	return index
}

func (b *Bridge) deliveryDueLocked(q queuedDelivery, snapshot api.Snapshot, work []api.WorkState, known bool, urgent bool) bool {
	if !b.state.Window.Replied || urgent || len(q.Parts) > 0 {
		return true
	}
	count, units := 0, 0
	for _, item := range b.state.Delivery.Queue {
		if !item.Held && item.Priority == q.Priority {
			count++
			body := item.Body
			if item.Projection != nil {
				body = item.Projection.Item.Text + item.Projection.Item.ChatText
			}
			units += textUnits(body)
		}
	}
	if count >= 3 || units >= textChunkUnits*7/10 {
		return true
	}
	delay := ordinaryDelay
	active := !known
	for _, w := range work {
		if !w.TaskEnded {
			active = true
		}
	}
	if !active && snapshot.Phase != "working" && snapshot.Phase != "sending" {
		delay = 2 * time.Second
	}
	// A burst arriving long after the last delivery is immediately eligible.
	base := b.state.Delivery.LastSent
	if delay < ordinaryDelay {
		base = max(base, q.At)
	}
	return b.now().Sub(time.UnixMilli(base)) >= delay
}

// Prepare the selected body first. An adjacent body may share its batch only
// after projection succeeds within the same observation and window.
func (b *Bridge) projectQueueLocked(ctx context.Context, index int) bool {
	q := b.state.Delivery.Queue[index]
	if q.Priority < resultPriority || q.Artifact != nil {
		return true
	}
	if !b.projectDeliveryBodyLocked(ctx, index) {
		return false
	}
	q = b.state.Delivery.Queue[index]
	if len(q.Parts) > 0 || q.BodyExcerpt {
		return true
	}
	if q.Priority == resultPriority && b.canMergeSameTurnLocked(q) {
		for i := 0; i < len(b.state.Delivery.Queue); i++ {
			other := b.state.Delivery.Queue[i]
			if other.Priority != progressPriority || !other.needsProjection() || !b.sameTurnMergeableEntryLocked(other, true) {
				continue
			}
			if other.Route != q.Route || other.TurnKey != q.TurnKey || other.PromptAt != q.PromptAt || (other.Held && !q.Held) {
				continue
			}
			if !b.projectDeliveryBodyLocked(ctx, i) {
				return false
			}
			q = b.state.Delivery.Queue[index]
		}
	}
	window, owner, bot := b.state.Window, b.state.OwnerID, b.state.BotID
	merged := q.Body
	for i := index + 1; i < len(b.state.Delivery.Queue); i++ {
		other := b.state.Delivery.Queue[i]
		if other.Held || other.Priority != q.Priority {
			continue
		}
		if !sameDeliveryBatch(q, other) || !b.replyCurrentLocked(other) {
			break
		}
		if !b.projectDeliveryBodyLocked(ctx, i) {
			return window == b.state.Window && owner == b.state.OwnerID && bot == b.state.BotID &&
				index < len(b.state.Delivery.Queue) && q.Key == b.state.Delivery.Queue[index].Key && b.replyCurrentLocked(q)
		}
		other = b.state.Delivery.Queue[i]
		if !mergeableDelivery(q, other) || !fitsText(merged+progressDivider+other.Body) {
			break
		}
		merged += progressDivider + other.Body
	}
	return true
}

func (q queuedDelivery) needsProjection() bool {
	if q.Projection != nil {
		return true
	}
	return !q.Projected && (q.Body == formerDesktopHint || textchannel.NeedsCardProjection(api.Item{Text: q.Body}))
}

func (b *Bridge) projectDeliveryBodyLocked(ctx context.Context, index int) bool {
	q := b.state.Delivery.Queue[index]
	if !q.needsProjection() {
		return true
	}
	if ctx.Err() != nil {
		return false
	}
	if q.Projection == nil {
		source := q.Body
		if source == formerDesktopHint {
			source = "<a2ui>"
		}
		b.state.Delivery.Queue[index].Projection = &deliveryProjection{Item: api.Item{Kind: "assistant", Text: source}}
	}
	return b.projectDeferredLocked(ctx, index)
}

func sameDeliveryBatch(first, next queuedDelivery) bool {
	if (first.TaskCard || next.TaskCard) && !isControlDelivery(first) && !isControlDelivery(next) {
		return false
	}
	return !next.Held && first.Route == next.Route && first.PromptAt == next.PromptAt &&
		next.Priority == first.Priority && next.Artifact == nil && !next.BodyExcerpt && len(next.Parts) == 0
}

type sameTurnGroupKey struct {
	route    replyroute.Token
	turnKey  string
	promptAt int64
}

func (b *Bridge) sameTurnMergeableEntryLocked(q queuedDelivery, allowProjection bool) bool {
	if q.TurnKey == "" || q.TaskCard || q.Artifact != nil ||
		q.BodyExcerpt || len(q.Parts) > 0 || q.ApprovalID != "" || q.QuestionID != "" ||
		isControlDelivery(q) || strings.HasSuffix(q.Key, ":files") {
		return false
	}
	if !allowProjection && (q.Projection != nil || q.needsProjection()) {
		return false
	}
	if q.Priority != progressPriority && q.Priority != resultPriority {
		return false
	}
	if !b.replyCurrentLocked(q) || b.deliveryAttemptedLocked(q.Key) {
		return false
	}
	for _, member := range q.Members {
		if b.deliveryAttemptedLocked(member) {
			return false
		}
	}
	return true
}

func (b *Bridge) canMergeSameTurnLocked(q queuedDelivery) bool {
	return b.sameTurnMergeableEntryLocked(q, false)
}

func (b *Bridge) pendingSameTurnProjectionTargetLocked(q queuedDelivery) (queuedDelivery, bool) {
	if q.Priority != progressPriority || !b.sameTurnMergeableEntryLocked(q, true) {
		return queuedDelivery{}, false
	}
	for _, other := range b.state.Delivery.Queue {
		if other.Priority != resultPriority || !other.needsProjection() || !b.sameTurnMergeableEntryLocked(other, true) {
			continue
		}
		if other.Route == q.Route && other.TurnKey == q.TurnKey && other.PromptAt == q.PromptAt && (!q.Held || other.Held) {
			return other, true
		}
	}
	return queuedDelivery{}, false
}

func (b *Bridge) deliveryIndexLocked(key string) int {
	for i, q := range b.state.Delivery.Queue {
		if q.Key == key || slices.Contains(q.Members, key) {
			return i
		}
	}
	return -1
}

// Merge unattempted plain-text progress and final replies from the same route
// and Turn in original queue order before priority selection can invert them.
func (b *Bridge) coalesceSameTurnLocked() {
	queue := b.state.Delivery.Queue
	type group struct {
		indices     []int
		hasProgress bool
		resultIndex int
	}
	groups := make(map[sameTurnGroupKey]*group)
	for i, q := range queue {
		if !b.canMergeSameTurnLocked(q) {
			continue
		}
		key := sameTurnGroupKey{route: q.Route, turnKey: q.TurnKey, promptAt: q.PromptAt}
		g := groups[key]
		if g == nil {
			g = &group{resultIndex: -1}
			groups[key] = g
		}
		g.indices = append(g.indices, i)
		if q.Priority == progressPriority {
			g.hasProgress = true
		} else if q.Priority == resultPriority {
			g.resultIndex = i
		}
	}
	mergedAt := make(map[int]queuedDelivery)
	remove := make(map[int]bool)
	for _, g := range groups {
		if !g.hasProgress || g.resultIndex < 0 {
			continue
		}
		target := queue[g.resultIndex]
		var bodies []string
		var members []string
		var desktopFiles []string
		mergedCount := 0
		publishedAt := target.PublishedAt
		projected := target.Projected
		for _, idx := range g.indices {
			item := queue[idx]
			if item.Held && !target.Held {
				continue
			}
			mergedCount++
			bodies = append(bodies, item.Body)
			if len(item.Members) > 0 {
				members = append(members, item.Members...)
			} else {
				members = append(members, item.Key)
			}
			desktopFiles = append(desktopFiles, item.DesktopFiles...)
			publishedAt = max(publishedAt, item.PublishedAt)
			projected = projected || item.Projected
		}
		if mergedCount <= 1 {
			continue
		}
		batchKey := "batch:" + textDigest(strings.Join(members, "\x00"))
		if b.deliveryAttemptedLocked(batchKey) {
			continue
		}
		for _, idx := range g.indices {
			item := queue[idx]
			if item.Held && !target.Held {
				continue
			}
			if idx != g.resultIndex {
				remove[idx] = true
			}
		}
		target.Key = batchKey
		target.Members = members
		target.Body = strings.Join(bodies, turnReplyDivider)
		target.DesktopFiles = desktopFiles
		target.PublishedAt = publishedAt
		target.Projected = projected
		target.Priority = resultPriority
		mergedAt[g.resultIndex] = target
	}
	if len(mergedAt) == 0 {
		return
	}
	next := make([]queuedDelivery, 0, len(queue)-len(remove))
	for i, q := range queue {
		if remove[i] {
			continue
		}
		if merged, ok := mergedAt[i]; ok {
			q = merged
		}
		next = append(next, q)
	}
	b.state.Delivery.Queue = next
}

func mergeableDelivery(first, next queuedDelivery) bool {
	return sameDeliveryBatch(first, next) && !next.needsProjection()
}

func (b *Bridge) freezeDeliveryLocked(index int) queuedDelivery {
	q := b.state.Delivery.Queue[index]
	if q.Artifact != nil || len(q.Parts) > 0 {
		return q
	}
	if len(q.Members) == 0 {
		q.Members = []string{q.Key}
	}
	if q.Priority >= resultPriority && !q.BodyExcerpt {
		keep := b.state.Delivery.Queue[:index+1]
		barrier := false
		for _, other := range b.state.Delivery.Queue[index+1:] {
			// Never merge action cards, files, partial replies, different priorities,
			// or held recovery results. Preserve FIFO within each priority.
			if !barrier && mergeableDelivery(q, other) && fitsText(q.Body+progressDivider+other.Body) {
				q.Body += progressDivider + other.Body
				if len(other.Members) > 0 {
					q.Members = append(q.Members, other.Members...)
				} else {
					q.Members = append(q.Members, other.Key)
				}
				q.DesktopFiles = append(q.DesktopFiles, other.DesktopFiles...)
			} else {
				if other.Priority == q.Priority && !other.Held {
					barrier = true
				}
				keep = append(keep, other)
			}
		}
		b.state.Delivery.Queue = keep
	}
	if len(q.Members) > 1 {
		q.Key = "batch:" + textDigest(strings.Join(q.Members, "\x00"))
	}
	q.Parts = chunks(q.Body)

	b.state.Delivery.Queue[index] = q
	return q
}

const formerDesktopHint = "请在桌面端 Caelis Bot 查看这条回复。"

func capacityPreview(body string) string {
	// Complete Markdown blocks only, explicitly labelled as an excerpt. Never
	// fabricate a summary or silently cut a code block / the middle of a result.
	prefix := "回复节选（非全文）：\n\n"
	result := ""
	for _, block := range markdownBlocks(body) {
		if !fitsText(prefix + result + block.text) {
			break
		}
		result += block.text
	}
	if strings.TrimSpace(result) == "" {
		return ""
	}
	return prefix + result
}

func (b *Bridge) nextDeliveryPart(q queuedDelivery) (string, string, string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i, part := range q.Parts {
		key := b.deliveryPartKeyLocked(q.Key, i)
		old := b.state.Outputs[key]
		switch old.State {
		case "accepted":
			continue
		case "unknown", "rejected":
			return "", "", old.State
		case "":
			if part != "" {
				return part, key, ""
			}
		default:
			return "", "", "obsolete"
		}
	}
	return "", "", "accepted"
}
func (b *Bridge) lastDeliveryPart(q queuedDelivery, key string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := len(q.Parts) - 1; i >= 0; i-- {
		if q.Parts[i] != "" {
			return b.deliveryPartKeyLocked(q.Key, i) == key
		}
	}
	return false
}

func (b *Bridge) cardFits(q queuedDelivery) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	needed := 0
	for i := range q.Parts {
		if b.state.Outputs[b.deliveryPartKeyLocked(q.Key, i)].State != "accepted" {
			needed++
		}
	}
	return needed <= b.remainingLocked(true)
}
func (b *Bridge) finishDelivery(key, state string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.finishDeliveryLocked(key, state)
}

func (b *Bridge) finishDeliveryLocked(key, state string) {
	for i, q := range b.state.Delivery.Queue {
		if q.Key != key {
			continue
		}
		if q.Artifact == nil {
			for _, member := range q.Members {
				b.deliveryDispositionLocked(member, state, "delivery:"+q.Key)
			}
			if len(q.Members) == 0 {
				b.deliveryDispositionLocked(q.Key, state, "")
			}
		}
		b.state.Delivery.Queue = append(b.state.Delivery.Queue[:i], b.state.Delivery.Queue[i+1:]...)
		delete(b.preparedFiles, key)
		_ = b.saveLocked()
		return
	}
}

func (b *Bridge) deliverySignalsLocked(s api.Snapshot, work []api.WorkState) bool {
	d := &b.state.Delivery
	urgent := d.Phase != s.Phase && (s.Phase == "failed" || s.Phase == "interrupted")
	d.Phase = s.Phase
	signals := map[string]string{}
	for _, w := range work {
		key := w.Runtime + "\x00" + w.Task.ID + "\x00" + w.ExecutionKey
		signal := fmt.Sprintf("%t:%s", w.TaskEnded, w.Task.Status)
		if prior := d.WorkerSignals[key]; prior != signal && (w.TaskEnded || w.Task.Status == "failed") {
			urgent = true
		}
		signals[key] = signal
	}
	d.WorkerSignals = signals
	return urgent
}
