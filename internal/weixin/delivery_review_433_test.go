package weixin

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/replyroute"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

func TestReview433PendingSiblingCanSendDuringAnswerUncertainty(t *testing.T) {
	for _, state := range []string{"dispatching", "unknown"} {
		for _, queued := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/queued=%t", state, queued), func(t *testing.T) {
				f := newDeliveryFixture(t)
				store := f.b.host.TextControl
				original := api.Item{ID: "questions", TurnKey: "worker-turn", Kind: "assistant", Status: "completed",
					AsyncCallID: "worker-call", AsyncQuestions: []api.AsyncQuestion{
						{Title: "Confirm the scope"}, {Title: "Choose a region"}, {Title: "Choose a color"},
					}}
				if _, err := store.AsyncWorkCard(original, "worker-runtime", "worker-task"); err != nil {
					t.Fatal(err)
				}
				publish := func(id string) api.Item {
					t.Helper()
					card, err := store.PresentWorkerQuestion(id, nil, "runtime")
					if err != nil {
						t.Fatal(err)
					}
					card.SeenAt = f.now.UnixMicro() + 1
					f.snapshot.Items = []api.Item{card}
					return card
				}
				publish("Q1")
				card := publish("Q2")
				if queued {
					f.b.state.Window.Used = windowSendLimit
					f.poll()
					if len(f.b.state.Delivery.Queue) != 1 || !strings.Contains(f.b.state.Delivery.Queue[0].Body, "/answer Q1") {
						t.Fatal("missing old combined card", f.b.state.Delivery.Queue)
					}
				}
				started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
				store.SetAsyncWorkAnswerer(func(ctx context.Context, _ textchannel.Inbound, _, _, _, _ string) (api.Receipt, error) {
					close(started)
					select {
					case <-release:
					case <-ctx.Done():
					}
					return api.Receipt{Outcome: "unknown"}, nil
				})
				go func() {
					defer close(done)
					store.Handle(t.Context(), textchannel.Inbound{Channel: "desktop", Conversation: "local", ID: "answer", Text: "/answer Q1 yes"}, api.Snapshot{})
				}()
				select {
				case <-started:
				case <-done:
					t.Fatal("answer did not reach the original Worker")
				case <-time.After(5 * time.Second):
					t.Fatal("answer admission stalled")
				}
				if state == "unknown" {
					close(release)
					<-done
					f.hook = func(body string) string {
						if strings.Contains(body, "/answer Q2") {
							return "malformed response"
						}
						return `{"ret":0}`
					}
				} else {
					defer func() {
						close(release)
						<-done
					}()
				}

				f.snapshot.Items = nil
				f.window("new")
				f.poll()
				assertDeliveryTexts(t, f)
				f.snapshot.Items = []api.Item{card, card}
				f.poll()
				got := f.sent()
				if len(got) != 1 || !strings.Contains(got[0], "/answer Q2") || strings.Contains(got[0], "/answer Q1") {
					t.Fatal("pending sibling was blocked or offered the uncertain question", got)
				}
				if questions := store.ChannelQuestions(card.ID); questions[0].State != state || questions[0].Reason != "" || questions[1].State != "" {
					t.Fatal("sender changed original question lifecycle", questions)
				}
				f.reopen()
				publish("Q3")
				f.poll()
				recoverDelivery(f, "again")
				all := strings.Join(f.sent(), "\n")
				if strings.Count(all, "/answer Q2") != 1 || strings.Count(all, "/answer Q3") != 1 || strings.Contains(all, "/answer Q1") {
					t.Fatal("changing the card replayed a pending field or blocked the new one", f.sent())
				}
			})
		}
	}
}

func TestReview433QueuedPromptSurvivesMissingObservationAndSources(t *testing.T) {
	f := newDeliveryFixture(t)
	f.prompt("old")
	f.b.state.Window.Used = windowSendLimit
	f.reply("old", "Old decision", true)
	prompt := f.b.state.Delivery.Queue[0].PromptAt
	if prompt == 0 {
		t.Fatal("fixture did not associate a native prompt")
	}
	// The durable queue is still present, but neither observation cache nor
	// original native input is available when the output item is seen again.
	f.reopen()
	delete(f.b.state.Delivery.Seen, "item:old")
	f.snapshot.Items = f.snapshot.Items[1:]
	f.snapshot.InputSources = nil
	f.poll()
	if f.b.state.Delivery.Queue[0].PromptAt != prompt || f.b.state.Delivery.Seen["item:old"].PromptAt != prompt {
		t.Fatal("re-observation erased durable prompt evidence", f.b.state.Delivery.Queue[0], f.b.state.Delivery.Seen["item:old"])
	}
	f.advance(time.Second)
	f.prompt("new")
	f.reply("new", "New progress", false)
	recoverDelivery(f, "refresh")
	if strings.Contains(strings.Join(f.sent(), "\n"), "Old decision") {
		t.Fatal("stale reply resurfaced", f.sent())
	}
}

func TestReview433FileEntryFollowsItsPromptButOriginalPartsSurvive(t *testing.T) {
	for _, tc := range []struct {
		name        string
		first       string
		preview     bool
		independent bool
	}{
		{name: "unattempted"},
		{name: "preview-only", preview: true},
		{name: "accepted-first-part", first: "accepted"},
		{name: "unknown-first-part", first: "unknown"},
		{name: "independent-report", independent: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDeliveryFixture(t)
			f.prompt("files")
			f.b.state.Window.Used = windowSendLimit
			var artifacts []api.Artifact
			for i := range 24 {
				artifacts = append(artifacts, api.Artifact{ID: fmt.Sprintf("fixture-%d", i), Name: fmt.Sprintf("fixture-%02d-%s.txt", i, strings.Repeat("x", 100))})
			}
			f.snapshot.Items = append(f.snapshot.Items, api.Item{ID: "files-only", Kind: "assistant", Status: "completed",
				TurnKey: "files", ChatOwner: "runtime", SeenAt: f.now.UnixMicro() + 1, Artifacts: artifacts})
			if tc.independent {
				f.snapshot.ReportSources = []api.ReportSource{{RuntimeOwner: "runtime", ReportID: "original-worker-report", TurnKey: "files", Phase: "completed"}}
			}
			f.poll()
			key := "item:files-only:files"
			index := -1
			for i, q := range f.b.state.Delivery.Queue {
				if q.Key == key {
					index = i
				}
				if q.Artifact != nil && (q.PromptAt != 0 || f.b.state.Outputs[q.Key].Attempts != 0) {
					t.Fatal("synthetic file upload acquired text ordering or an HTTP attempt", q)
				}
			}
			if index < 0 {
				t.Fatal("missing queued file text entry")
			}
			var first outbound
			if tc.first != "" {
				q := f.b.freezeDeliveryLocked(index)
				if len(q.Parts) < 2 {
					t.Fatal("file entry must have a remaining part")
				}
				first = outbound{State: tc.first, Attempts: 1, ClientID: "file-entry-part", Digest: textDigest(q.Parts[0])}
				f.b.state.Outputs[key+":0"] = first
			}
			if tc.preview {
				f.b.state.Outputs[key+":preview"] = outbound{State: "accepted", Attempts: 1, ClientID: "file-entry-preview"}
			}
			f.advance(time.Second)
			f.prompt("next")
			f.reply("next", "New progress", false)
			f.reopen()
			recoverDelivery(f, "refresh")
			all := strings.Join(f.sent(), "\n")
			switch {
			case tc.first == "accepted":
				if strings.Contains(all, artifacts[0].Name) || !strings.Contains(all, artifacts[len(artifacts)-1].Name) ||
					f.b.state.Outputs[key+":0"].ClientID != first.ClientID {
					t.Fatal("started file text did not resume from the original receipt", f.sent())
				}
			case tc.first == "unknown":
				if strings.Contains(all, "fixture-") || f.b.state.Outputs[key+":0"].ClientID != first.ClientID ||
					f.b.state.Outputs[key+":0"].State != "unknown" {
					t.Fatal("unknown original part replayed or its receipt changed")
				}
			case tc.independent:
				if !strings.Contains(all, artifacts[len(artifacts)-1].Name) {
					t.Fatal("new progress blocked an independent file result")
				}
			default:
				if strings.Contains(all, "fixture-") || f.b.state.Outputs[key].Reason != "newer_reply_delivered" {
					t.Fatal("stale unstarted file text was replayed", f.b.state.Outputs[key])
				}
			}
			for _, artifact := range artifacts {
				if out := f.b.state.Outputs[artifactKey("files", artifact.ID)]; out.State != "deferred" || out.Attempts != 0 {
					t.Fatal("refresh changed actual file upload policy", out)
				}
			}
		})
	}
}

func TestReview433BlockedOutputAndStatusRetireStaleReplies(t *testing.T) {
	for _, poll := range []bool{false, true} {
		t.Run(fmt.Sprintf("poll=%t", poll), func(t *testing.T) {
			f := newDeliveryFixture(t)
			f.b.state.Delivery.Queue = []queuedDelivery{
				{Key: "item:old", Priority: resultPriority, InputID: "A", Body: "Stale", PromptAt: f.now.Add(-time.Minute).UnixMicro()},
				{Key: "item:pending", Priority: resultPriority, InputID: "A", Body: "Still pending", Held: true},
			}
			f.b.state.Delivery.DeliveredPrompts = map[string]deliveredPrompt{"": {At: f.now.UnixMicro()}}
			f.b.state.PauseUntil = f.now.Add(time.Minute).UnixMilli()
			if poll {
				f.poll()
				f.reopen()
				if out := f.b.state.Outputs["item:old"]; out.Reason != "newer_reply_delivered" {
					t.Fatal("cooldown poll did not persist stale retirement", out)
				}
			}
			f.b.handleLocalCommand(t.Context(), f.p, inbound{ID: "A", Text: "/status"})
			if len(f.sent()) != 0 {
				t.Fatal("cooldown allowed a send", f.sent())
			}
			f.reopen()
			if out := f.b.state.Outputs["item:old"]; out.Reason != "newer_reply_delivered" {
				t.Fatal("status did not persist stale retirement", out)
			}
			for _, q := range f.b.state.Delivery.Queue {
				if q.Key == "local:A" && strings.Contains(q.Body, "待发消息：1；") {
					return
				}
			}
			t.Fatal("status counted retired replies", f.b.state.Delivery.Queue)
		})
	}
}

func TestReview433CollectOnlyObsoleteRouteCursors(t *testing.T) {
	f := newDeliveryFixture(t)
	routes, err := replyroute.Open(f.root)
	if err != nil {
		t.Fatal(err)
	}
	f.b.host.ReplyRoutes = routes
	wx := f.b.endpointLocked()
	admit := func(endpoint replyroute.Endpoint, id string) {
		t.Helper()
		if receipt, err := routes.Submit(replyroute.WithSource(t.Context(), endpoint), routeReceiptEngine{}, api.Submission{ID: id}, nil); err != nil || receipt.Outcome != "accepted" {
			t.Fatal(receipt, err)
		}
	}
	admit(wx, "old")
	old, ok := routes.Current("runtime", wx)
	if !ok {
		t.Fatal("no original route")
	}
	f.b.state.Delivery.DeliveredPrompts = map[string]deliveredPrompt{"runtime": {Generation: old.Generation, At: f.now.UnixMicro()}}
	f.b.state.Delivery.Queue = []queuedDelivery{{Key: "item:old", Route: old, Body: "Old route", Priority: resultPriority, InputID: "A", Held: true}}
	f.advance(2 * windowMaxAge)
	f.b.output(t.Context(), nil)
	if len(f.b.state.Delivery.DeliveredPrompts) != 1 {
		t.Fatal("age alone removed a still valid cursor")
	}
	tg := replyroute.Endpoint{Channel: "telegram", Binding: "fixture-tg"}
	target := routeAdmissionFixture{view: f.snapshot, submit: func(in api.Submission) api.Receipt {
		return api.Receipt{ID: in.ID, Outcome: "unknown"}
	}}
	if _, err := routes.Submit(replyroute.WithSource(t.Context(), tg), target, api.Submission{ID: "uncertain"}, nil); err != nil {
		t.Fatal(err)
	}
	f.b.output(t.Context(), nil)
	if len(f.b.state.Delivery.DeliveredPrompts) != 1 || len(f.b.state.Delivery.Queue) != 1 {
		t.Fatal("temporary route fence collected live queue state")
	}
	admit(tg, "switch")
	f.b.output(t.Context(), nil)
	f.reopen()
	if len(f.b.state.Delivery.DeliveredPrompts) != 0 || f.b.state.Outputs["item:old"].Reason != "destination_changed" {
		t.Fatal("old generation or its queue survived collection", f.b.state.Delivery.DeliveredPrompts, f.b.state.Outputs)
	}
	admit(wx, "return")
	recoverDelivery(f, "refresh")
	if strings.Contains(strings.Join(f.sent(), "\n"), "Old route") {
		t.Fatal("returning to Weixin revived old work", f.sent())
	}
}
