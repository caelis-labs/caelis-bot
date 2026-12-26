//go:build webfixture

// This deterministic adapter is acceptance evidence, not a real model/Runtime.
package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/desktop"
	"github.com/caelis-labs/caelis-bot/internal/websurface"
)

const drawerFixtureApprovalID = "fixture-web-acp-command"

type engine struct {
	mu     sync.Mutex
	state  api.Snapshot
	root   string
	drawer bool
	reader bool
}

func (e *engine) Snapshot() api.Snapshot {
	e.mu.Lock()
	defer e.mu.Unlock()
	b, _ := json.Marshal(e.state)
	var v api.Snapshot
	_ = json.Unmarshal(b, &v)
	return v
}
func (e *engine) save() {
	e.state.Revision++
	b, _ := json.Marshal(e.state)
	_ = os.WriteFile(filepath.Join(e.root, "fixture-state.json"), b, 0600)
}
func (*engine) Connect(context.Context) error { return nil }
func (*engine) Close(context.Context) error   { return nil }
func (e *engine) Interrupt(context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.state.Phase = "idle"
	e.state.CanSend = true
	e.state.CanInterrupt = false
	e.save()
	return nil
}
func (e *engine) Submit(_ context.Context, in api.Submission, files []api.InputFile) (api.Receipt, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, item := range e.state.Items {
		if item.RequestID == in.ID && item.Kind == "user" {
			return api.Receipt{ID: in.ID, Outcome: "accepted"}, nil
		}
	}
	e.state.Items = append(e.state.Items, api.Item{ID: in.ID, RequestID: in.ID, Kind: "user", Text: in.Text, Status: "completed"})
	e.state.LastReceipt = api.Receipt{ID: in.ID, Outcome: "accepted"}
	e.state.Phase = "thinking"
	e.state.CanSend = false
	e.state.CanInterrupt = true
	e.save()
	go func() {
		text := "这是测试后端的流式回复，不会调用真实模型。"
		if len(files) > 0 {
			text = fmt.Sprintf("已通过真实附件路径收到 %d 个文件。", len(files))
		}
		if strings.Contains(in.Text, "审批") {
			e.mu.Lock()
			e.state.Approvals = append(e.state.Approvals, api.Approval{ID: in.ID + "-approval", Owner: "conversation", Title: "允许测试操作？", Description: "这是无外部效果的验收请求。", Status: "pending", Choices: []api.Choice{{ID: "allow", Label: "允许一次", Scope: "once"}, {ID: "deny", Label: "拒绝", Scope: "once"}}})
			e.state.Phase = "approval"
			e.save()
			e.mu.Unlock()
			return
		}
		if strings.Contains(in.Text, "问题") {
			e.mu.Lock()
			e.state.Items = append(e.state.Items, api.Item{ID: in.ID + "-question", Kind: "assistant", Text: "请选择测试方案。", Status: "completed", QuestionCards: []api.QuestionCard{{ShortID: "q-fixture", Binding: in.ID, Title: "希望使用哪种方案？", Options: []string{"简洁", "详细"}, State: ""}}})
			e.state.CanSend = true
			e.state.CanInterrupt = false
			e.state.Phase = "idle"
			e.save()
			e.mu.Unlock()
			return
		}
		for i := 1; i <= len([]rune(text)); i++ {
			time.Sleep(70 * time.Millisecond)
			e.mu.Lock()
			id := in.ID + "-reply"
			if i == 1 {
				e.state.Items = append(e.state.Items, api.Item{ID: id, Kind: "assistant", Status: "inProgress"})
			}
			item := &e.state.Items[len(e.state.Items)-1]
			item.Text = string([]rune(text)[:i])
			if i == len([]rune(text)) {
				item.Status = "completed"
				item.Artifacts = []api.Artifact{{ID: "fixture-result", Name: "result.txt"}}
				e.state.Phase = "idle"
				e.state.CanSend = true
				e.state.CanInterrupt = false
				e.state.CanInterrupt = false
			}
			e.save()
			e.mu.Unlock()
		}
	}()
	return e.state.LastReceipt, nil
}
func (e *engine) Decide(_ context.Context, d api.Decision) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := range e.state.Approvals {
		a := &e.state.Approvals[i]
		if a.ID == d.ID && a.Status == "pending" && (d.Choice == "allow" || d.Choice == "deny") {
			a.Status = "resolved"
			a.Resolution = &api.ApprovalResolution{ChoiceID: d.Choice, Outcome: "handled", Scope: "once"}
			e.state.Phase = "idle"
			e.state.CanSend = true
			e.state.CanInterrupt = false
			e.save()
			return nil
		}
	}
	return errors.New("stale decision")
}
func (e *engine) Artifact(id string) (string, error) {
	if e.reader {
		switch id {
		case "REPORT.html", "interactive.htm", "pages.pdf", "rows.csv", "trend.png":
			return filepath.Join(e.root, id), nil
		}
	}
	if id != "fixture-result" {
		return "", errors.New("not owned")
	}
	return filepath.Join(e.root, "result.txt"), nil
}

// Read-only synthetic projections: these never create or execute a Worker.
func (e *engine) SurfaceTasks() []api.Task {
	return []api.Task{{ID: "fixture-task", Title: "整理验收记录", Status: "completed", Result: "已整理测试记录。此记录为 fixture，没有执行外部任务。"}, {ID: "fixture-running", Title: "等待测试确认", Status: "running"}}
}
func (e *engine) SurfaceTaskConversation(_ context.Context, id string) (api.TaskConversation, error) {
	if id == "fixture-task" {
		return api.TaskConversation{Status: "completed", Messages: []api.TaskConversationMessage{{ID: "fixture-task-message", Role: "assistant", Text: "已整理测试记录。此记录为 fixture，没有执行外部任务。"}}}, nil
	}
	if id == "fixture-running" {
		return api.TaskConversation{Status: "running", Messages: []api.TaskConversationMessage{{ID: "fixture-working-message", Role: "assistant", Text: "测试任务正在等待确认。"}}}, nil
	}
	return api.TaskConversation{}, errors.New("task not owned")
}

func (e *engine) ListTasks() []api.Task { return e.SurfaceTasks() }
func (e *engine) ReadTaskConversation(ctx context.Context, id string) (api.TaskConversation, error) {
	return e.SurfaceTaskConversation(ctx, id)
}
func (e *engine) ObserveTask(_ context.Context, id string) (api.WorkObservation, error) {
	for _, task := range e.ListTasks() {
		if task.ID == id {
			out := api.WorkObservation{State: api.WorkState{Task: task}}
			if e.drawer && task.ID == "fixture-running" {
				v := e.Snapshot()
				for _, approval := range v.Approvals {
					if approval.Owner == "task" && approval.ID == drawerFixtureApprovalID {
						approval.TaskID = task.ID
						out.Approvals = append(out.Approvals, approval)
					}
				}
				out.State.Activity, out.Owner.Observe = "idle", true
				out.Items = []api.Item{{ID: "fixture-worker-intro", Kind: "assistant", Text: "正在核对审批范围。", Status: "completed"}}
			}
			return out, nil
		}
	}
	return api.WorkObservation{}, errors.New("task not owned")
}

// The approval's only possible effect is a state update in this temporary fixture.
func seedDrawerFixture(e *engine) {
	const command = `pnpx modern-web-guidance@latest search "toolbar button icons accessibility"`
	now := time.Now()
	stamp := now.UnixMicro()
	e.state.Items = []api.Item{
		{ID: "drawer-intro", Kind: "assistant", Status: "completed", SeenAt: stamp - 3, Text: "我会核对原 Worker 的接单回执。"},
		{ID: "drawer-question", Kind: "assistant", Status: "completed", SeenAt: stamp - 2, Text: "验收记录用哪种格式？",
			QuestionCards: []api.QuestionCard{{ShortID: "Q1", Binding: "fixture-expired-generation", Title: "验收记录用哪种格式？", State: "expired", ExpiresAt: now.Unix() - 1}}},
		{ID: "drawer-later", Kind: "assistant", Status: "completed", SeenAt: stamp, Text: "继续核对后续验收。"},
	}
	wait := int64(10000)
	e.state.Approvals = []api.Approval{{
		ID: drawerFixtureApprovalID, TurnKey: "worker-turn", SeenAt: stamp - 1, Owner: "task", TaskID: "fixture-running",
		TaskTitle: "等待测试确认", Title: command, Action: "permission", Status: "pending",
		Command: &api.ApprovalCommand{Tool: "run_command", Line: command, Directory: "/fixture/web-worker", BypassSandbox: new(true), WaitMsBeforeAsync: &wait},
		Choices: []api.Choice{{ID: "allow", Label: "允许这一次", Scope: "allow_once"}, {ID: "deny", Label: "拒绝", Scope: "reject_once"}},
	}}
}

func seedReceiptFixture(e *engine) {
	seedDrawerFixture(e)
	now := time.Now()
	past := time.Date(2026, 10, 21, 0, 0, 0, 0, time.UTC)
	if !past.Before(now) {
		past = now.Add(-time.Hour)
	}
	e.state.Items[0].Text = "这组请求仅用于验证原回执和待答问题。"
	e.state.Items[1].Text = "合成的 Worker 请求"
	card := func(id, title, state, reason string, deadline time.Time) api.QuestionCard {
		return api.QuestionCard{ShortID: id, Binding: "isolated-" + id, Title: title,
			State: state, Reason: reason, ExpiresAt: deadline.Unix(), WorkerSource: true}
	}
	e.state.Items[1].QuestionCards = []api.QuestionCard{
		card("Q16", "", "unknown", "deadline", past),
		card("Q17", "", "unknown", "deadline", past),
		card("Q18", "", "unknown", "", now.Add(time.Hour)),
		card("Q19", "验收记录用哪种格式？", "", "", now.Add(time.Hour)),
	}
	e.state.Items[1].QuestionCards[2].ReceiptKey = "fixture-attempt-Q18"
	e.state.Items[1].QuestionCards[3].Options = []string{"简洁摘要", "完整记录"}
	e.state.Items[1].QuestionCards[3].TaskTitle = "等待测试确认"
	e.state.Approvals[0].Title = "允许查看合成验收记录？"
	e.state.Approvals[0].Action = "查看合成验收记录"
	e.state.Approvals[0].Command = nil
}

func main() {
	reader := flag.Bool("reader", false, "fixed synthetic document reader samples in the fixture profile")
	chatFusion := flag.Bool("chat-fusion", false, "ordered multi-session chat acceptance")
	interactions := flag.Bool("interactions", false, "controlled Runtime receipt acceptance")
	drawer := flag.Bool("drawer", false, "share seeded task approvals with the Worker pane")
	receiptNotices := flag.Bool("receipt-notices", false, "seed isolated expired and active receipt notifications")
	root := flag.String("data-dir", "", "dedicated fixture profile")
	assets := flag.String("assets", "frontend/dist", "compiled shared assets")
	listen := flag.String("listen", "127.0.0.1:9318", "listener")
	origin := flag.String("origin", "http://127.0.0.1:9318", "browser origin")
	flag.Parse()
	if !filepath.IsAbs(*root) {
		log.Fatal("absolute dedicated fixture data directory required")
	}
	if err := os.MkdirAll(*root, 0700); err != nil {
		log.Fatal(err)
	}
	if *chatFusion {
		if err := serveChatFusion(*root, *assets, *listen); err != nil {
			log.Fatal(err)
		}
		return
	}
	e := &engine{root: *root, drawer: *drawer || *receiptNotices, state: api.Snapshot{Revision: 1, Connection: "ready", CanSend: true, Phase: "idle", Items: []api.Item{}, Approvals: []api.Approval{}, Reviews: []api.Review{}, References: []api.Reference{}}}
	if b, err := os.ReadFile(filepath.Join(*root, "fixture-state.json")); err == nil {
		if json.Unmarshal(b, &e.state) != nil {
			log.Fatal("invalid fixture state")
		}
	} else if errors.Is(err, os.ErrNotExist) {
		if *receiptNotices {
			seedReceiptFixture(e)
		} else if *drawer {
			seedDrawerFixture(e)
		}
	}
	if *reader {
		e.reader = true
		message := api.Item{ID: "reader", TurnKey: "reader", Kind: "assistant", Status: "completed", Text: "Quarterly report"}
		for _, name := range []string{"REPORT.html", "interactive.htm", "rows.csv", "pages.pdf", "trend.png"} {
			message.Artifacts = append(message.Artifacts, api.Artifact{ID: name, Name: name})
		}
		e.state.Items = []api.Item{message}
	}
	_ = os.WriteFile(filepath.Join(*root, "result.txt"), []byte("CaelisBot Linux Web fixture result\n"), 0600)
	var runtime api.Engine = e
	var controlled *interactionEngine
	if *interactions {
		controlled = newInteractionEngine(e)
		runtime = controlled
	}
	b, s, err := desktop.NewWebFixture(*root, runtime)
	if err != nil {
		log.Fatal(err)
	}
	observe := func() { b.ObserveChat(e.Snapshot()) }
	if controlled != nil {
		observe = configureInteractions(controlled, b)
	}
	go func() {
		for range time.Tick(100 * time.Millisecond) {
			observe()
		}
	}()
	if controlled == nil {
		answerScope := rand.Text()
		b.SetQuestionLifecycle(func(items []api.Item) ([]api.Item, uint64) {
			v := e.Snapshot()
			for i := range items {
				for _, original := range v.Items {
					if items[i].ID == original.ID {
						items[i].QuestionCards = original.QuestionCards
						for n := range items[i].QuestionCards {
							items[i].QuestionCards[n].AnswerScope = answerScope
						}
					}
				}
			}
			return items, 0
		}, nil, nil)
		if *receiptNotices {
			b.SetQuestionReceiptReader(func(id, binding, key string) string {
				for _, item := range e.Snapshot().Items {
					for _, card := range item.QuestionCards {
						if card.ShortID == id && card.Binding == binding && card.State == "unknown" && card.ReceiptKey == key {
							return card.State
						}
					}
				}
				return ""
			})
			b.ConfigureWorkerQuestions(func(id string) []api.QuestionCard {
				var cards []api.QuestionCard
				if id == "fixture-running" {
					for _, item := range e.Snapshot().Items {
						for _, card := range item.QuestionCards {
							card.AnswerScope = answerScope
							cards = append(cards, card)
						}
					}
				}
				return cards
			}, nil)
		}
		b.SetQuestionAnswerer(func(_ context.Context, id, binding, value, request string) string {
			if !strings.HasPrefix(request, answerScope+".") {
				return "这次提交的卡片已失效，请刷新后重新作答。"
			}
			e.mu.Lock()
			defer e.mu.Unlock()
			for i := range e.state.Items {
				for j := range e.state.Items[i].QuestionCards {
					q := &e.state.Items[i].QuestionCards[j]
					if q.ShortID == id && q.Binding == binding && q.State == "" {
						q.State = "answered"
						e.state.Items = append(e.state.Items, api.Item{ID: request, Kind: "user", Text: value, Status: "completed"})
						e.save()
						return "回答已提交，等待后续回复。"
					}
				}
			}
			return "问题已结束。"
		})
	}
	b.ConfigureWorkerTaskView(e)
	server, err := websurface.New(websurface.Config{Directory: filepath.Join(*root, "Web"), Origins: []string{*origin}, Version: "FIXTURE · no real model"}, websurface.Services{App: e, Backend: b, Surface: s}, os.DirFS(*assets))
	if err != nil {
		log.Fatal(err)
	}
	defer server.Close()
	fmt.Println("FIXTURE:", *origin)
	fmt.Println("Pairing code file:", filepath.Join(*root, "Web", "pairing-code"))
	log.Fatal(http.ListenAndServe(*listen, server))
}
