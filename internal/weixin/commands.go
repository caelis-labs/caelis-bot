package weixin

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

func localCommand(body string) bool {
	fields := strings.Fields(body)
	if len(fields) > 0 && strings.EqualFold(fields[0], "/model") {
		return true
	}
	if len(fields) != 1 {
		return false
	}
	switch strings.ToLower(fields[0]) {
	case "/refresh", "/r", "/help", "/status", "/stop":
		return true
	}
	return false
}

func RecognizedCommand(body string) bool {
	return localCommand(body) || textchannel.RecognizedCommand(body)
}

func (b *Bridge) recordInput(owner string, in inbound, status string) {
	body := in.Text
	if in.hasMedia() && body == "" {
		body = "[微信附件]"
	}
	b.host.RecordInput(textchannel.Inbound{
		Channel: "weixin", Conversation: owner + "\x00" + in.ContextToken, ID: in.ID, Text: body, InputStatus: status,
		ControlCommand: in.isControl(),
	}, in.Secret)
}

func (b *Bridge) localFeedback(ctx context.Context, p *protocol, in inbound, body string) {
	b.mu.Lock()
	if b.state.Window.InputID != in.ID && b.state.Inputs[in.ID] != "handled" {
		b.mu.Unlock()
		return
	}
	b.enqueueDeliveryLocked(queuedDelivery{Key: "local:" + in.ID, Body: body, Priority: resultPriority})
	_ = b.saveLocked()
	b.mu.Unlock()
	b.output(ctx, p)
}

func (b *Bridge) handleLocalCommand(ctx context.Context, p *protocol, in inbound) {
	command := strings.ToLower(strings.TrimSpace(in.Text))
	fields := strings.Fields(command)
	if len(fields) > 0 && fields[0] == "/model" {
		b.mu.Lock()
		owner := b.endpointLocked().Binding
		b.mu.Unlock()
		var view textchannel.ModelView
		switch len(fields) {
		case 1:
			view = b.picker.Open(ctx, b.host.Resident, owner)
		case 2:
			view = b.picker.Choose(ctx, b.host.Resident, owner, fields[1])
		default:
			view.Text = textchannel.StaleModel
		}
		b.localFeedback(ctx, p, in, view.PlainText())
		return
	}
	switch command {
	case "/refresh", "/r":
		var feedback string
		if b.host.ReplyRoutes != nil {
			b.mu.Lock()
			endpoint := b.endpointLocked()
			b.mu.Unlock()
			s := b.host.Snapshot()
			b.mu.Lock()
			// Dispatch admits paired commands in inbox order. Receive may
			// already have advanced the send window to a later batch member.
			ok := !b.closed && !b.updating && b.state.Enabled && b.state.RemovalID == "" &&
				endpoint == b.endpointLocked() && b.host.ReplyRoutes.Refresh(s, endpoint, in.ID)
			b.mu.Unlock()
			feedback = textchannel.RefreshFeedback(s, ok)
			if !ok {
				b.localFeedback(ctx, p, in, feedback)
				return
			}
		}
		b.mu.Lock()
		if b.state.Window.InputID != in.ID {
			// A newer input owns both its own reply and the new window.
			// Do not spend a second slot or release held continuations here.
			b.mu.Unlock()
			return
		}
		b.state.Window.Recover = true
		b.rotateDeliveriesLocked()
		for i := range b.state.Delivery.Queue {
			if _, paired := b.pendingSameTurnProjectionTargetLocked(b.state.Delivery.Queue[i]); paired {
				b.state.Delivery.Queue[i].Held = false
			}
		}
		for i := range b.state.Delivery.Queue {
			if b.state.Delivery.Queue[i].Priority == resultPriority {
				b.state.Delivery.Queue[i].Held = false
			}
		}
		// /r continues original body parts; recoverable progress is re-read from
		// the bounded current shared IM, never from a second transcript.
		// Accepted / unknown intents are reconciled by their original keys, never replayed.
		_ = b.saveLocked()
		b.mu.Unlock()
		b.recoverProgress()
		b.output(ctx, p)
		b.mu.Lock()
		used := b.state.Window.Used
		pendingProjection := false
		for _, q := range b.state.Delivery.Queue {
			if q.Projection != nil && !q.Held && b.replyCurrentLocked(q) {
				pendingProjection = true
				break
			}
		}
		b.mu.Unlock()
		if used == 0 && !pendingProjection {
			if feedback == "" {
				feedback = "当前没有可继续推送的正文或进展。"
			}
			b.localFeedback(ctx, p, in, feedback)
		}

	case "/help":
		b.localFeedback(ctx, p, in, textchannel.ChannelHelp+"\n/r 也可续发。审批和回答请带编号，如 /approve A1 2、/answer Q1 1。")
	case "/status":
		phase := "主 Bot：正在连接"
		if b.host.Snapshot != nil {
			s := b.host.Snapshot()
			if s.Connection == "ready" || s.Connection == "connected" {
				phase = "主 Bot：空闲"
				if s.Phase == "working" || s.Phase == "sending" || s.CanInterrupt {
					phase = "主 Bot：正在工作"
				}
			}
		}
		b.mu.Lock()
		b.rotateDeliveriesLocked()
		b.retireStaleRepliesLocked()
		used, pending, exhausted := b.state.Window.Used, len(b.state.Delivery.Queue), b.state.Window.Exhausted
		if b.state.PendingFinal != "" {
			pending++
		}
		_ = b.saveLocked()
		b.mu.Unlock()
		budget := fmt.Sprintf("本轮微信发送估计 %d/%d", used, windowSendLimit)
		if exhausted {
			budget = "本轮微信发送窗口可能已用尽"
		}
		b.localFeedback(ctx, p, in, fmt.Sprintf("%s%s\n待发消息：%d；%s", phase, b.host.Resident.Status(ctx), pending, budget))
	case "/stop":
		if b.host.Interrupt == nil {
			b.localFeedback(ctx, p, in, "当前无法提交停止请求。")
			return
		}
		work, cancel := context.WithTimeout(ctx, 25*time.Second)
		err := b.host.Interrupt(work)
		cancel()
		if err != nil {
			b.localFeedback(ctx, p, in, "停止结果尚未确认；请用 /status 核对原工作。")
		} else {
			b.localFeedback(ctx, p, in, "停止请求已提交，正在核对原工作。")
		}
	}
}
