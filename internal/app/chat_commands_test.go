package app

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/bot"
	"github.com/caelis-labs/caelis-bot/internal/chatlog"
	"github.com/caelis-labs/caelis-bot/internal/replyroute"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

func TestRemoteCommandsAreHiddenFromChatAcrossReload(t *testing.T) {
	a, _ := fixtureApp(t, newTestEngine(), Host{})
	classified, plain := true, false
	items := []api.Item{
		{ID: "channel-input:refresh", RequestID: "refresh", Kind: "user", Text: " /R ", Status: "received"},
		{ID: "channel-input:status", RequestID: "status", Kind: "user", Text: "/status", Status: "received"},
		{ID: "channel-input:private", RequestID: "private", Kind: "user", Text: "回答内容已隐藏", RemoteCommand: &plain},
		{ID: "channel-input:path", RequestID: "path", Kind: "user", Text: "/usr/local/bin"},
		{ID: "channel-input:caption", RequestID: "caption", Kind: "user", Text: "/status", RemoteCommand: &plain},
		{ID: "control-input:local", RequestID: "local", Kind: "user", Text: "/status"},
		{ID: "control-input:reply", RequestID: "reply", Kind: "user", Text: "yes", RemoteCommand: &classified, QuestionReply: &api.QuestionReply{ShortID: "Q1", Binding: "original", Outcome: "accepted"}},
		{ID: "control:status-original", Kind: "controlNotice", Text: "original status receipt"},
	}
	for _, origin := range []struct{ id, channel string }{
		{"refresh", "weixin"}, {"status", "telegram"}, {"path", "weixin"}, {"local", "desktop"},
	} {
		if err := a.textControl.RecordOrigin(origin.id, textchannel.Origin{Channel: origin.channel, Conversation: "fixture"}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(s *backend.Service) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if len(s.Snapshot().Items) != len(items) {
				continue
			}
			got := s.ChatSnapshot(0, "", "").Snapshot.Items
			if len(got) != 6 {
				t.Fatalf("command leaked or caption/receipt disappeared: %+v", got)
			}
			for _, item := range got {
				if item.RequestID == "refresh" || item.RequestID == "status" {
					t.Fatalf("control input appeared in chat: %+v", item)
				}
			}
			return
		}
		t.Fatal("original IM rows did not load")
	}
	a.Backend.ObserveChat(api.Snapshot{Items: items})
	check(a.Backend)
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := backend.NewService(newTestEngine(), nil, nil, nil, nil)
	reopened.ConfigureChat(filepath.Join(a.root, "chat.sqlite"))
	reopened.ConfigureLegacyRemoteCommand(a.legacyRemoteCommand)
	t.Cleanup(func() { _ = reopened.Shutdown() })
	check(reopened)
}

type idleActivityEngine struct {
	*testEngine
	api.ConversationRuntime
	activityMu       sync.Mutex
	session          string
	renewals, calls  int
	unsynced, upload bool
	submitted        map[string]string
}

func (e *idleActivityEngine) Snapshot() api.Snapshot {
	e.activityMu.Lock()
	defer e.activityMu.Unlock()
	return api.Snapshot{CanSend: true, ChatOwner: e.session}
}

func (e *idleActivityEngine) ConversationState() api.ConversationState {
	e.activityMu.Lock()
	defer e.activityMu.Unlock()
	return api.ConversationState{Session: e.session, Observed: !e.unsynced, Idle: true, ChatOwner: e.session}
}

func (e *idleActivityEngine) RenewIdleConversation(_ context.Context, _ string, _ api.ConversationState) error {
	e.activityMu.Lock()
	defer e.activityMu.Unlock()
	e.renewals++
	e.session = "replacement"
	return nil
}

func (e *idleActivityEngine) Submit(_ context.Context, in api.Submission, files []api.InputFile) (api.Receipt, error) {
	e.activityMu.Lock()
	defer e.activityMu.Unlock()
	e.calls++
	if _, exists := e.submitted[in.ID]; !exists {
		e.submitted[in.ID] = e.session
		e.upload = len(files) == 1 && in.ModelInputOverride != ""
	}
	return api.Receipt{ID: in.ID, Outcome: "accepted", ChatOwner: e.submitted[in.ID]}, nil
}

func TestFirstPromptRespectsRecentHumanControls(t *testing.T) {
	for _, name := range []string{"first", "first-attachment", "after-control", "path"} {
		controlFirst := name == "after-control"
		owner, want := "replacement", 1
		if controlFirst {
			owner, want = "original", 0
		}
		for _, channel := range []string{"desktop", "telegram", "weixin"} {
			t.Run(name+"/"+channel, func(t *testing.T) {
				engine := &idleActivityEngine{testEngine: newTestEngine(), session: "original", unsynced: true, submitted: map[string]string{}}
				var files []api.InputFile
				a, root := fixtureApp(t, engine, Host{ResolveFiles: func([]string) ([]api.InputFile, error) { return files, nil }, ConsumeFiles: func([]string) error { return nil }})
				if name == "first-attachment" {
					p := filepath.Join(t.TempDir(), "selected.txt")
					if err := os.WriteFile(p, []byte("synthetic"), 0600); err != nil {
						t.Fatal(err)
					}
					files = []api.InputFile{{Name: "selected.txt", Path: p}}
					backend.ConfigureWorkerInputs(a.Backend, filepath.Join(root, "WorkerInputs"))
				}
				startNoticeResident(t, a)
				a.companion.ConfigureReplyRoutes(a.replyRoutes)
				a.Backend.SetUserSubmitter(a.companion.SubmitUser)
				ctx := t.Context()
				last := time.Now().Truncate(time.Microsecond).Add(-14 * 24 * time.Hour)
				a.Backend.ObserveChat(api.Snapshot{Items: []api.Item{
					{ChatOwner: "original", ID: "outgoing:old", RequestID: "old", Kind: "user", Status: "accepted", Text: "previous user message", SeenAt: last.UnixMicro()},
				}})
				if activity, err := a.Backend.BotConversationActivity(ctx, "", "original", time.Time{}); err != nil || !activity.First.Equal(last) {
					t.Fatal("history not ready", activity, err)
				}
				if controlFirst {
					control := api.Submission{ID: "desktop-dismiss", Text: "/dismiss Q999"}
					for range 2 {
						if receipt, err := a.Backend.Submit(ctx, control); err != nil || receipt.Outcome != "accepted" {
							t.Fatalf("desktop command was not handled: %v %v", receipt, err)
						}
					}
					if channel != "desktop" {
						a.textControl.Handle(ctx, textchannel.Inbound{Channel: channel, Conversation: "peer", ID: "remote-status", Text: "/status"}, a.Backend.Snapshot())
					}
					waitChatInputs(t, func() []api.Item { return a.Backend.ChatSnapshot(0, "", "").Snapshot.Items }, control.ID)
					if activity, err := a.Backend.BotConversationActivity(ctx, control.ID, "original", time.Time{}); err != nil || activity.Duplicate || !activity.LastUser.Equal(last) {
						t.Fatalf("control receipt affected conversation activity or retry: %v %v", activity, err)
					}

				}
				in := api.Submission{ID: channel + ":ordinary", Text: "continue with my question"}
				if name == "path" {
					in.Text = "/usr/local/bin contains what?"
				}
				if len(files) > 0 {
					in.FileIDs = []string{"selected"}
				}
				endpoint := replyroute.Endpoint{Channel: "local"}
				submit := a.Backend.Submit
				if channel != "desktop" {
					endpoint = replyroute.Endpoint{Channel: channel, Binding: "fixture-pair"}
					ctx = replyroute.WithSource(ctx, endpoint)
					ingress := api.Item{ID: "channel-input:" + in.ID, RequestID: in.ID, Kind: "user", Status: "received", Text: in.Text}
					a.Backend.ObserveChat(api.Snapshot{Items: []api.Item{ingress}})
					submit = func(ctx context.Context, input api.Submission) (api.Receipt, error) {
						return backend.SubmitRemote(ctx, a.Backend, input, files)
					}
				}
				// Finish the fixture writes while the feed is still unsynced.
				// The bounded policy read must see the aged conversation, with
				// no admitted model message for this incoming request.
				if activity, err := a.Backend.BotConversationActivity(ctx, in.ID, "original", time.Time{}); err != nil || activity.Duplicate || !activity.First.Equal(last) || !activity.LastUser.Equal(last) {
					t.Fatal("ingress changed the prior conversation", activity, err)
				}
				engine.activityMu.Lock()
				engine.unsynced = false
				engine.activityMu.Unlock()
				if receipt, err := submit(ctx, in); err != nil || receipt.Replayed || receipt.ChatOwner != owner || receipt.Outcome != "accepted" {
					t.Fatalf("ordinary input was not accepted: %v %v", receipt, err)
				}
				if activity, err := a.Backend.BotConversationActivity(ctx, in.ID, owner, time.Time{}); err != nil || !activity.Duplicate {
					t.Fatalf("the original native submission was not remembered: %t %v", activity.Duplicate, err)
				}
				token, ok := a.replyRoutes.Current(owner, endpoint)
				if !ok || !a.replyRoutes.IsInput(token, in.ID) {
					t.Fatal("wrong delivery destination", token)
				}
				if receipt, err := submit(ctx, in); err != nil || !receipt.Replayed || receipt.ChatOwner != owner || !a.replyRoutes.Matches(token) || receipt.Outcome != "accepted" {
					t.Fatalf("ordinary retry did not return its receipt: %v %v", receipt, err)
				}
				activity, err := a.Backend.BotConversationActivity(ctx, "", owner, last.Add(time.Hour))
				engine.activityMu.Lock()
				defer engine.activityMu.Unlock()
				if err != nil || activity.Recent != 1 || activity.Prior != 1-want {
					t.Fatalf("wrong chat owner or repeated input after retry: expected owner=%q submitted owner=%q renewals=%d submissions=%d activity=%+v err=%v", owner, engine.submitted[in.ID], engine.renewals, len(engine.submitted), activity, err)
				}
				if engine.upload != (len(files) > 0) {
					t.Fatal("attachment did not reach model input")
				}
				if engine.calls != 1 || engine.renewals != want || engine.submitted[in.ID] != owner || len(engine.submitted) != 1 {
					t.Fatalf("wrong binding or duplicate message: %d %v", engine.renewals, engine.submitted)
				}
			})
		}
	}
}

func TestResidentFeedSyncWakesIdleConversation(t *testing.T) {
	root := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		e := &idleActivityEngine{testEngine: newTestEngine(), session: "main", unsynced: true}
		r, err := bot.NewForRuntime(filepath.Join(root, "bot.json"), "fixture", nil)
		if err != nil {
			t.Fatal(err)
		}
		routes, err := replyroute.Open(root)
		if err != nil {
			t.Fatal(err)
		}
		controls, err := textchannel.Open(root, nil)
		if err != nil {
			t.Fatal(err)
		}
		srv := backend.NewService(e, nil, nil, nil, nil)
		defer srv.Shutdown()
		a := &Application{engine: e, Backend: srv, textControl: controls, replyRoutes: routes, companion: r}
		r.ConfigureIdleConversation(func(context.Context, string, string, time.Time) (chatlog.Activity, error) {
			last := time.Now().Add(-4 * 24 * time.Hour)
			return chatlog.Activity{First: last, LastUser: last}, nil
		})
		r.Start(e)
		defer r.Close()
		a.observeResident(ctx, &residentRuntime{engine: e, bot: r})
		defer func() { cancel(); a.workers.Wait() }()
		// The visible snapshot stays ready throughout bootstrap and sync.
		snapshot := api.Snapshot{Connection: "ready", Phase: "completed", RuntimeOwner: "main", CanSend: true}
		e.snapshots <- snapshot
		synctest.Wait()
		if e.renewals != 0 {
			t.Fatal("premature renewal")
		}
		e.unsynced = false
		e.snapshots <- snapshot
		synctest.Wait()
		if e.renewals != 1 {
			t.Fatal("missed native readiness edge", e.renewals)
		}
	})
}
