package weixin

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/replyroute"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

func (b *Bridge) observeDelivery(s api.Snapshot) map[string]deliveryBody {
	kinds := b.outputKinds(s)
	prompts := deliveryPrompts(s)
	b.mu.Lock()
	window, owner, bot := b.state.Window, b.state.OwnerID, b.state.BotID
	startAt := b.state.Delivery.StartAt
	if startAt == 0 {
		startAt = window.InputAt
	}
	legacyResults := b.migrateDeliveryLocked(kinds)
	var candidates []api.Item
	type publication struct {
		token replyroute.Token
		at    int64
	}
	routes := map[string]publication{}
	if window.InputID != "" && owner != "" {
		for _, item := range s.Items {
			if !readyDeliveryItem(item) || item.ChatHistoryOnly && b.host.ReplyRoutes != nil || item.ID == "" || item.Kind != "assistant" && !textchannel.IsCardTool(item) {
				continue
			}
			key := outputKey(item)
			token, at, current := b.itemRouteLocked(item)
			if !current {
				continue
			}
			routes[key] = publication{token, at}
			_, observed := b.state.Delivery.Seen[key]
			fresh := at != 0 && at >= startAt*1000
			// Receipt and prompt metadata still reconcile below. Only output
			// eligible for delivery or recovery needs a new projected body.
			if (fresh || observed || legacyResults[item.ID]) && (b.canEnqueueDeliveryLocked(key) || b.recoverableDispositionLocked(key)) {
				candidates = append(candidates, item)
			}
		}
	}
	b.mu.Unlock()
	bodies := make(map[string]deliveryBody, len(candidates))
	for _, item := range candidates {
		bodies[outputKey(item)] = captureDeliveryBody(item)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if window.InputID != b.state.Window.InputID || owner != b.state.OwnerID || bot != b.state.BotID {
		return nil
	}
	d := &b.state.Delivery
	if d.StartAt == 0 {
		d.StartAt = b.state.Window.InputAt
	}
	if d.Seen == nil {
		d.Seen = map[string]deliveryObservation{}
	}
	b.rotateDeliveriesLocked()
	for _, item := range s.Items {
		cardTool := textchannel.IsCardTool(item)
		item.Artifacts = slices.DeleteFunc(slices.Clone(item.Artifacts), textchannel.IsCardArtifact)
		if item.ID == "" || item.Kind != "assistant" && item.Kind != "tool" {
			continue
		}
		if window.InputID == "" && legacyResults[item.ID] {
			continue // wait for a window before consuming a known pending result
		}
		key := outputKey(item)
		token := routes[key].token
		if b.host.ReplyRoutes != nil && (token.Generation == 0 || !b.host.ReplyRoutes.Matches(token)) {
			continue
		}
		body, projected := bodies[key]
		if projected && body.projection == nil {
			item.Text = body.text
		}
		encoded, _ := json.Marshal(struct {
			Text, Status string
			Artifacts    []api.Artifact
			Projection   *deliveryProjection
		}{item.Text, item.Status, item.Artifacts, body.projection})
		ready := readyDeliveryItem(item)
		seen, observed := d.Seen[key]
		priority := progressPriority
		if kinds[item.ID] == "final" || kinds[item.ID] == "task" || item.Status == "failed" {
			priority = resultPriority
		}
		promptAt := max(seen.PromptAt, deliveryPromptAt(item, prompts[item.TurnKey], replyroute.Session(s)))
		// Prompt provenance uses the original IM cursor. Window freshness and
		// expiry use the publication of this version on this generation.
		if token.Generation != 0 {
			item.SeenAt = routes[key].at
		}
		plainTurnText := projected && item.Kind == "assistant" && item.Task == nil && body.projection == nil && item.TurnKey != ""
		fileEntry := key + ":files"
		for _, q := range d.Queue {
			if q.Route == token && (q.Key == key || q.Key == fileEntry) {
				// An earlier observation can outlive both native provenance and
				// the observation cache in the durable spool.
				promptAt = max(promptAt, q.PromptAt)
			}
		}
		next := deliveryObservation{Digest: textDigest(string(encoded)), Ready: ready, Priority: priority, PromptAt: promptAt}
		d.Seen[key] = next
		classificationChanged := observed && seen.Priority == progressPriority && priority == resultPriority
		// Rotation only retires progress. Capacity can retire any priority, so
		// require positive promotion evidence before reviving an evicted result.
		retiredProgress := classificationChanged || b.state.Outputs[key].Reason == "new_input"
		promoted := ready && priority == resultPriority && retiredProgress && b.recoverableDispositionLocked(key)
		// A completed commentary may subsequently become the native terminal item.
		// Promote its unattempted delivery, never repeat an accepted commentary.
		for i := range d.Queue {
			q := &d.Queue[i]
			if q.Route == token && (q.Key == key || q.Key == fileEntry) {
				q.PublishedAt = cmp.Or(q.PublishedAt, item.SeenAt)
				q.PromptAt = cmp.Or(q.PromptAt, promptAt)
			}
			if q.Route == token && q.Key == key && len(q.Parts) == 0 {
				if item.Task != nil {
					q.TaskCard = true
				} else if plainTurnText {
					q.TurnKey = cmp.Or(q.TurnKey, item.TurnKey)
				}
			}
			if (q.Key == key || slices.Contains(q.Members, key)) && priority < q.Priority {
				q.Priority = priority
			}
		}
		// Recover delivery ordering for receipts written before the spool stored
		// the prompt cursor, when the original native provenance is still visible.
		if b.state.Outputs[key].State == "accepted" || b.state.Outputs[key+":preview"].State == "accepted" ||
			b.state.Outputs[fileEntry].State == "accepted" || b.state.Outputs[fileEntry+":preview"].State == "accepted" {
			b.recordDeliveredPromptLocked(token, promptAt)
		}
		sameContent := observed && seen.Digest == next.Digest && seen.Ready == next.Ready
		// Legacy observations have no classification. They cannot prove a lost
		// batch member was unattempted; only an explicit retirement marker can.
		if !ready || sameContent && !classificationChanged && !promoted {
			continue
		}
		// Restored/paged history with no cursor cannot become new output.
		historical := !observed && (item.SeenAt == 0 || item.SeenAt < d.StartAt*1000)
		if historical && !legacyResults[item.ID] {
			if _, exists := b.state.Outputs[key]; !exists {
				b.state.Outputs[key] = outbound{State: "skip"}
			}
			b.deferOldArtifactsLocked(item, "skip")
			continue
		}
		if !observed && b.state.Window.InputID == "" {
			b.state.Outputs[key] = outbound{State: "skip"}
			b.deferOldArtifactsLocked(item, "skip")
			continue
		}
		if priority == progressPriority && !observed && item.SeenAt < b.state.Window.InputAt*1000 && !legacyResults[item.ID] {
			b.state.Outputs[key] = outbound{State: "superseded", Reason: "new_input"}
			b.deferOldArtifactsLocked(item, "deferred")
			continue
		}
		if kinds[item.ID] == "question" || len(item.QuestionCards) > 0 || len(item.AsyncQuestions) > 0 {
			continue
		}
		oldFiles := !observed && item.SeenAt < b.state.Window.InputAt*1000
		held := legacyResults[item.ID] || oldFiles && d.PausedWindow != ""
		if projected && (item.Kind == "assistant" || cardTool) && (body.projection != nil || strings.TrimSpace(item.Text) != "") && item.Text != api.SilentReminder {
			// iLink has only plain text, with no underline entity or safe markup.
			if body.projection == nil && item.Task != nil && item.Task.Title != "" && body.text != item.Task.Title {
				body.text = item.Task.Title + "\n\n" + body.text
			}
			candidate := queuedDelivery{Route: token, Key: key, Body: body.text, Projection: body.projection, Priority: priority, Held: held, PublishedAt: item.SeenAt, PromptAt: promptAt, TaskCard: item.Task != nil}
			if plainTurnText {
				candidate.TurnKey = item.TurnKey
			}
			if oldFiles || b.remainingProgressLocked() <= 0 {
				candidate.DesktopFiles = artifactNames(item.Artifacts)
			}
			if promoted {
				b.restoreRetiredDeliveryLocked(candidate)
			} else {
				b.enqueueDeliveryLocked(candidate)
			}
		}
		fileSlots := max(0, b.remainingProgressLocked())
		if oldFiles {
			fileSlots = 0
		}
		// A settled text reply may have contained a projected card even if
		// the original IM item has no prose.
		if body.projection == nil && strings.TrimSpace(item.Text) == "" && len(item.Artifacts) > fileSlots && !deliveryAttempt(b.state.Outputs[key]) {
			if names := artifactNames(item.Artifacts); len(names) > 0 {
				deferred := artifactNames(item.Artifacts[fileSlots:])
				// The file list is a text reply. Actual artifact uploads retain
				// their own keys, budget and original deferral receipts below.
				b.enqueueDeliveryLocked(queuedDelivery{Route: token, Key: fileEntry, Body: "文件: " + strings.Join(names, "\n\n文件: "), DesktopFiles: deferred, Priority: resultPriority, Held: held, PublishedAt: item.SeenAt, PromptAt: promptAt})
			}
		}
		if oldFiles {
			b.deferOldArtifactsLocked(item, "deferred")
			continue // recovering text cannot reactivate old nonurgent files
		}
		for _, artifact := range item.Artifacts {
			if artifact.ID == "" || !fileName(artifact.Name) {
				continue
			}
			file := artifact
			b.enqueueDeliveryLocked(queuedDelivery{Route: token, Key: artifactKey(item.TurnKey, artifact.ID), Priority: progressPriority, Artifact: &file, TurnKey: item.TurnKey})
		}
	}
	// The old source-bound progress spool is intentionally not resumed. A known
	// unattempted terminal result above is retained for explicit /r recovery.
	if d.Initialized && d.Phase != "" && d.Phase != s.Phase {
		token, allowed := b.replyTokenLocked(replyroute.Session(s), "", b.now().UnixMicro())
		body := map[string]string{"failed": "Bot 未能完成当前工作。", "interrupted": "当前工作已停止。"}[s.Phase]
		if body != "" && allowed && (b.host.ReplyRoutes == nil || b.host.ReplyRoutes.IsInput(token, s.LastReceipt.ID)) {
			b.enqueueDeliveryLocked(queuedDelivery{Route: token, Key: "status:" + textDigest(s.RuntimeOwner+"\x00"+s.CurrentTurn+"\x00"+s.LastReceipt.ID+"\x00"+s.Phase), Body: body, Priority: resultPriority})
		}
	}
	b.state.Progress, b.state.ProgressBatch = nil, nil
	b.state.FinalProgressFor, b.state.FinalProgressIDs = "", nil
	// Keep an original known final ID until the shared IM presents it; startup
	// may initially have no visible history. Never synthesize its missing body.
	if d.Seen["item:"+b.state.PendingFinal].Ready {
		b.state.PendingFinal = ""
	}
	d.Initialized, b.state.LocalIMSeeded, b.state.MirrorV2 = true, true, true
	b.coalesceSameTurnLocked()
	b.reconcileQueuedPromptOrderLocked()
	// Bound observation metadata to the currently visible IM plus queued items.
	// Older paged items retain their original SeenAt and fail the freshness gate.
	if len(d.Seen) > 1024 {
		keep := map[string]deliveryObservation{}
		for _, item := range s.Items {
			if v, ok := d.Seen[outputKey(item)]; ok {
				keep[outputKey(item)] = v
			}
		}
		for _, q := range d.Queue {
			if v, ok := d.Seen[q.Key]; ok {
				keep[q.Key] = v
			}
			for _, member := range q.Members {
				if v, ok := d.Seen[member]; ok {
					keep[member] = v
				}
			}
		}
		d.Seen = keep
	}
	_ = b.saveLocked()
	return bodies
}

func readyDeliveryItem(item api.Item) bool {
	return item.Status == "completed" || item.Status == "accepted" || item.Status == "failed"
}

func (b *Bridge) canEnqueueDeliveryLocked(key string) bool {
	out, exists := b.state.Outputs[key]
	return !exists || out.State == "pending" || out.State == "preparing"
}

func (b *Bridge) enqueueDeliveryLocked(q queuedDelivery) {
	if !b.replyCurrentLocked(q) {
		return
	}
	if old := b.state.Outputs[q.Key+":compact"]; old.State != "" {
		b.state.Outputs[q.Key] = outbound{State: old.State, Reason: "delivery:" + q.Key + ":compact"}
		return
	}
	if !b.canEnqueueDeliveryLocked(q.Key) {
		return
	}
	for i, old := range b.state.Delivery.Queue {
		if slices.Contains(old.Members, q.Key) {
			return // frozen content belongs to its original batch/part receipts
		}
		if old.Key == q.Key {
			if len(old.Parts) == 0 {
				q.At, q.InputID, q.Held = old.At, old.InputID, old.Held
				b.state.Delivery.Queue[i] = q
			}
			return
		}
	}
	q.At, q.InputID = b.now().UnixMilli(), b.state.Window.InputID
	if q.Priority == resultPriority {
		if b.remainingLocked(true) == 0 {
			q.Held = true
		} else if b.state.Window.Recover {
			q.Held = false
		}
	}
	// Delivery content is bounded. Oversized results retain complete initial
	// Markdown blocks and an explicit route to the authoritative shared transcript.
	if q.Priority >= resultPriority && len(q.Body) > 64<<10 {
		q.Body = capacityPreview(q.Body)
		q.BodyExcerpt = true
	}
	bytes := len(q.Body)
	for _, pending := range b.state.Delivery.Queue {
		if !pending.Projected {
			bytes += len(pending.Body)
		}
	}
	if q.Priority >= resultPriority && bytes > 512<<10 {
		q.Body = capacityPreview(q.Body)
		q.BodyExcerpt = true
	}
	if len(b.state.Delivery.Queue) >= 128 {
		victim := -1
		for i, old := range b.state.Delivery.Queue {
			// Never displace frozen parts or higher/equal-priority current work.
			// A new result may replace a held older result; active cards always
			// displace lower-priority backlog rather than losing their priority.
			if len(old.Parts) == 0 && (old.Priority > q.Priority || old.Priority == q.Priority && q.Priority >= resultPriority && old.Held) && (victim < 0 || old.Priority > b.state.Delivery.Queue[victim].Priority) {
				victim = i
			}
		}
		if victim < 0 {
			if q.Priority >= resultPriority {
				b.retireTextLocked(q, "delivery_capacity")
			}
			return
		}
		old := b.state.Delivery.Queue[victim]
		b.retireTextLocked(old, "delivery_capacity")
		delete(b.preparedFiles, old.Key)
		b.state.Delivery.Queue = append(b.state.Delivery.Queue[:victim], b.state.Delivery.Queue[victim+1:]...)
	}
	b.state.Delivery.Queue = append(b.state.Delivery.Queue, q)
}

// A card larger than an entire fresh window can never be reviewed here.
// A temporary shortage still uses the scheduler's normal hold for renewal.
func (b *Bridge) approvalCard(a api.Approval) (string, string, error) {
	body, short, err := b.host.TextControl.Card(a)
	if err == nil && a.FileChange {
		parts := chunks(body)
		if len(parts) > windowSendLimit || strings.Join(parts, "") != body {
			a.DiffOmitted = true
			a.Details = ""
			return b.host.TextControl.Card(a)
		}
	}
	return body, short, err
}

func (b *Bridge) FileReviewDelivered(a api.Approval, short string) bool {
	key := "approval:" + a.ID + ":" + short
	b.mu.Lock()
	defer b.mu.Unlock()
	// The parent is accepted only after all its frozen parts are accepted.
	receipt := b.state.Outputs[key]
	return receipt.State == "accepted" && receipt.Reason == "delivery:"+key
}

func (b *Bridge) observeInteractions(s api.Snapshot) {
	control := b.host.TextControl
	if control == nil || s.Connection != "ready" && s.Connection != "connected" {
		return
	}
	// Use the existing lifecycle controller; no adapter-owned resolved/expiry
	// authority. Native renewal and explicit Worker finish close their own cards.
	var work []api.WorkState
	if b.host.WorkStates != nil {
		work = b.host.WorkStates()
	}
	if control.ReconcileAsync(s, work) != nil {
		return
	}
	var current []queuedDelivery
	for _, a := range s.Approvals {
		if a.Status != "pending" {
			continue
		}
		if _, claimed := control.Claimed(a.ID); claimed {
			continue
		}
		body, short, err := b.approvalCard(a)
		if err != nil || body == "" {
			continue
		}
		priority := approvalPriority
		if len(a.Questions) > 0 {
			priority = questionPriority
		}
		current = append(current, queuedDelivery{Key: "approval:" + a.ID + ":" + short, Body: body, Priority: priority, ApprovalID: a.ID})
	}
	published := make(map[string]questionDeliveryView)
	for _, item := range s.Items {
		if item.ChatHistoryOnly {
			continue
		}
		if _, duplicate := published[item.ID]; duplicate {
			continue
		}
		if len(item.AsyncQuestions) > 0 && len(control.AsyncButtonQuestions(item.ID)) == 0 {
			_, _ = control.AsyncCard(item, s.RuntimeOwner)
		}
		view := b.questionView(item.ID)
		if view.binding == "" {
			continue
		}
		published[item.ID] = view
	}
	valid := map[string]queuedDelivery{}
	for _, q := range current {
		valid[q.Key] = q
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	queuedFields := make(map[string]bool)
	keep := b.state.Delivery.Queue[:0]
	for _, q := range b.state.Delivery.Queue {
		if q.QuestionID != "" {
			view, visible := published[q.QuestionID]
			if !visible {
				view = b.questionView(q.QuestionID)
			}
			q, retained := b.reconcileQuestionDeliveryLocked(q, view, visible)
			if !retained {
				continue
			}
			if !q.WaitForQuestion && b.replyCurrentLocked(q) {
				for _, id := range q.QuestionFields {
					queuedFields[id] = true
				}
			}
			keep = append(keep, q)
			continue
		} else if q.Priority <= questionPriority {
			now, ok := valid[q.Key]
			// The same immutable short ID may have been queued by an older
			// renderer. Rebuild only before the first transport attempt.
			if ok && q.ApprovalID != "" && q.ApprovalID == now.ApprovalID && now.Body != q.Body && !b.deliveryAttemptedLocked(q.Key) {
				continue
			}
			if !ok || now.Body != q.Body {
				b.state.Outputs[q.Key] = outbound{State: "obsolete", Reason: "interaction_changed"}
				continue
			}
		}
		keep = append(keep, q)
	}
	b.state.Delivery.Queue = keep
	for _, q := range current {
		seenAt, owner, id := interactionPublication(q, s)
		token, allowed := b.replyTokenLocked(owner, id, seenAt)
		if !allowed {
			continue
		}
		q.Route = token
		b.enqueueDeliveryLocked(q)
	}
	for _, item := range s.Items {
		if item.ChatHistoryOnly {
			continue
		}
		if view, ok := published[item.ID]; ok {
			b.enqueueQuestionFieldsLocked(item, view, queuedFields)
			delete(published, item.ID)
		}
	}
}

func (b *Bridge) deliveryActionCurrent(q queuedDelivery, s api.Snapshot) bool {
	if q.Priority > questionPriority {
		return true
	}
	if b.host.TextControl == nil || s.Connection != "ready" && s.Connection != "connected" {
		return false
	}
	if q.ApprovalID != "" {
		if _, claimed := b.host.TextControl.Claimed(q.ApprovalID); claimed {
			return false
		}
		for _, a := range s.Approvals {
			if a.ID == q.ApprovalID && a.Status == "pending" {
				body, _, err := b.approvalCard(a)
				return err == nil && body == q.Body
			}
		}
		return false
	}
	for _, item := range s.Items {
		if item.ID == q.QuestionID && !item.ChatHistoryOnly {
			view := b.questionView(item.ID)
			_, matches := view.matches(q)
			return matches && view.binding == q.QuestionBinding
		}
	}
	return false
}

func (b *Bridge) observeNotices() {
	if b.host.TextControl == nil {
		return
	}
	notices := b.host.TextControl.Notices()
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, notice := range notices {
		if notice.Origin.Channel != "weixin" {
			continue
		}
		// Admission was recorded before the authenticated control could publish
		// this outcome. Window renewal cannot erase that original identity.
		intent := b.state.Outputs["notice:"+notice.ID]
		if intent.State != "pending" || intent.Reason != "control_feedback" {
			continue
		}
		b.enqueueDeliveryLocked(queuedDelivery{Key: "notice:" + notice.ID, Body: notice.Text, Priority: resultPriority})
	}
}

// Remember unattempted historical artifacts in the same receipt ledger so a
// later text/metadata refresh cannot turn them into newly prepared uploads.
func (b *Bridge) deferOldArtifactsLocked(item api.Item, state string) {
	for _, artifact := range item.Artifacts {
		if artifact.ID == "" || !fileName(artifact.Name) {
			continue
		}
		key := artifactKey(item.TurnKey, artifact.ID)
		if _, exists := b.state.Outputs[key]; !exists {
			b.state.Outputs[key] = outbound{State: state, Reason: "historical_file", ArtifactID: artifact.ID, FileName: artifact.Name, FileTurnKey: item.TurnKey}
		}
	}
}

// Register the original feedback key before calling the control authority. This
// is a delivery admission, not another interaction ledger. Existing notices at
// registration are history; a later outcome may use any still-valid window.
func (b *Bridge) expectNoticeLocked(in textchannel.Inbound, known []textchannel.Notice) string {
	id := textDigest(in.Channel + "\x00" + in.Conversation + "\x00" + in.ID)
	key := "notice:" + id
	if _, exists := b.state.Outputs[key]; exists {
		return ""
	}
	out := outbound{State: "pending", Reason: "control_feedback"}
	for _, notice := range known {
		if notice.ID == id {
			out = outbound{State: "skip", Reason: "historical_notice"}
			break
		}
	}
	b.state.Outputs[key] = out
	return key
}
