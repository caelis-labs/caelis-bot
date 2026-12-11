package weixin

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

func TestDeferredCardDeliverySurvivesQuotaAndColdSnapshot(t *testing.T) {
	f := newDeliveryFixture(t)
	f.b.host.Cards = textchannel.NewCardProjector(fstest.MapFS{"a2ui-channel.js": {Data: []byte("var A2uiChannel = { projectChannelCard: s => s }")}})
	f.b.state.Window.Used = windowSendLimit
	f.add("deferred-cards", "Original prose.", resultPriority)
	files := make(map[string]string)
	for n := 1; n <= 7; n++ {
		id := fmt.Sprint(n)
		path := filepath.Join(t.TempDir(), id+".a2ui")
		if err := os.WriteFile(path, []byte("original card "+id), 0600); err != nil {
			t.Fatal(err)
		}
		files[id] = path
		f.snapshot.Items[0].Artifacts = append(f.snapshot.Items[0].Artifacts, api.Artifact{ID: id, Name: id + ".a2ui", A2UI: true})
	}
	reads := 0
	f.b.host.Artifact = func(id string) (string, error) {
		reads++
		if id == "7" {
			t.Error("opened the seventh card")
		}
		return files[id], nil
	}
	f.poll()
	if reads != 0 || len(f.sent()) != 0 || f.used() != windowSendLimit || len(f.b.state.Delivery.Queue) != 1 {
		t.Fatalf("exhausted window opened files or lost the reply: reads=%d, sends=%d, used=%d, queue=%d", reads, len(f.sent()), f.used(), len(f.b.state.Delivery.Queue))
	}
	f.reopen()
	f.snapshot.Items = nil
	recoverDelivery(f, "deferred-recovery")
	sent := f.sent()
	if len(sent) != 1 || f.used() != 1 || reads != 6 || !strings.Contains(sent[0], "Original prose.") ||
		!strings.Contains(sent[0], "original card 6") || !strings.Contains(sent[0], "其余卡片已省略") {
		t.Fatalf("cold recovery lost original content or quota: reads=%d, sends=%q, used=%d", reads, sent, f.used())
	}
	f.poll()
	if len(f.sent()) != 1 || f.used() != 1 || reads != 6 {
		t.Fatal("settled deferred reply was read or charged again")
	}
}

func TestDeferredCardProjectionResumesCompletedBlocks(t *testing.T) {
	f := newDeliveryFixture(t)
	f.b.host.Cards = textchannel.NewCardProjector(fstest.MapFS{"a2ui-channel.js": {Data: []byte("var A2uiChannel = { projectChannelCard: s => s }")}})
	f.add("interrupted-cards", "Original text.", resultPriority)
	first, second := filepath.Join(t.TempDir(), "first.a2ui"), filepath.Join(t.TempDir(), "second.a2ui")
	for _, path := range []string{first, second} {
		if err := os.WriteFile(path, []byte(filepath.Base(path)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	f.snapshot.Items[0].Artifacts = []api.Artifact{{ID: "first", Name: "first.a2ui", A2UI: true}, {ID: "second", Name: "second.a2ui", A2UI: true}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	firstReads := 0
	f.b.host.Artifact = func(id string) (string, error) {
		if id == "first" {
			firstReads++
			return first, nil
		}
		cancel()
		return second, nil
	}
	f.b.output(ctx, f.p)
	queue := f.b.state.Delivery.Queue
	if len(f.sent()) != 0 || f.used() != 0 || len(queue) != 1 || queue[0].Projection == nil || len(queue[0].Projection.Cards) != 1 || len(queue[0].Parts) != 0 {
		t.Fatalf("a canceled attempt settled or discarded the original reply: sends=%v quota=%d queue=%+v", f.sent(), f.used(), queue)
	}
	f.b.host.Artifact = func(id string) (string, error) {
		if id == "first" {
			firstReads++
			return first, nil
		}
		return second, nil
	}
	f.reopen()
	f.snapshot.Items = nil
	f.poll()
	sent := f.sent()
	if firstReads != 1 || len(sent) != 1 || f.used() != 1 || !strings.Contains(sent[0], "first.a2ui") || !strings.Contains(sent[0], "second.a2ui") {
		t.Fatalf("recovery did not resume the unattempted body: first reads=%d, sends=%q, quota=%d", firstReads, sent, f.used())
	}
}
func TestDeferredCardKeepsLastSlotBatch(t *testing.T) {
	f := newDeliveryFixture(t)
	f.b.state.Window.Used = windowSendLimit - 1
	f.b.host.Cards = textchannel.NewCardProjector(fstest.MapFS{"a2ui-channel.js": {Data: []byte("var A2uiChannel = { projectChannelCard: s => s }")}})
	f.add("plain-result", "First result.", resultPriority)
	f.add("card-result", "Second result.\n\n<a2ui>\ncard text\n</a2ui>", resultPriority)
	f.poll()
	sent := f.sent()
	if len(sent) != 1 || f.used() != windowSendLimit || !strings.Contains(sent[0], "First result.") || !strings.Contains(sent[0], "card text") {
		t.Fatalf("projected neighbors lost their last-slot batch: sends=%q, quota=%d", sent, f.used())
	}
}
