package acp

import (
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/testsupport/eventfixture"
)

func TestACPSystemEventsThroughStdioAndRestart(t *testing.T) {
	opts := fixtureOptions(t, "resident-input")
	e := fixtureEngine(t, opts, false)
	if err := e.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	notices := append(eventfixture.Notices(),
		api.SystemMessage{ID: "inbox-notice", Source: api.SystemCallback, Inbox: &api.InboxEvent{Receipts: []string{"private-receipt"}}},
		api.SystemMessage{ID: "worker-report", Source: api.SystemWorkerResult, Results: []api.ResultEvent{{Task: "test-task", Status: "completed", Execution: "original", Report: "worker-report"}}})
	for _, m := range notices {
		if r, err := e.SubmitSystem(t.Context(), m); err != nil || r.Outcome == "rejected" {
			t.Fatal(m.Source, r, err)
		}
		v := waitFor(t, e, func(v api.Snapshot) bool { return v.CanSend && v.LastReceipt.ID == m.ID && v.Phase == "completed" })
		// The independent stdio Agent echoes all received text blocks.
		if len(v.Items) == 0 {
			t.Fatal("missing echo", m.Source)
		}
		reply := v.Items[len(v.Items)-1]
		if reply.Kind != "assistant" || strings.Count(reply.Text, m.NativeInput().Text) != 1 || strings.Contains(reply.Text, "private-receipt") || len(v.InputSources) != 0 {
			t.Fatal("wrong outbound or route", m.Source, reply.Kind)
		}
	}
	if err := e.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	e = fixtureEngine(t, opts, false)
	if err := e.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	before := e.Snapshot()
	for _, m := range notices {
		m.Text = "new display"
		if r, err := e.SubmitSystem(t.Context(), m); err != nil || r.Outcome != "accepted" {
			t.Fatal(m.Source, r, err)
		}
		m.Grants = []string{"changed"}
		if r, err := e.SubmitSystem(t.Context(), m); err == nil || r.Outcome != "rejected" {
			t.Fatal("missed conflict", m.Source, r, err)
		}
	}
	if v := e.Snapshot(); len(v.Items) != len(notices) || v.Revision != before.Revision || len(v.ReportSources) != 1 {
		t.Fatal("replay or notification leak", len(v.Items), len(v.ReportSources))
	}
	human := api.Submission{ID: "literal-marker", Text: notices[2].NativeInput().Text}
	if _, err := e.Submit(t.Context(), human, nil); err != nil {
		t.Fatal(err)
	}
	v := waitFor(t, e, func(v api.Snapshot) bool { return v.CanSend && v.LastReceipt.ID == human.ID })
	if len(v.InputSources) != 1 || v.Items[len(v.Items)-2].Kind != "user" || v.Items[len(v.Items)-2].Text != human.Text || e.SystemReceipt(human.ID).Outcome != "unknown" {
		t.Fatal("human marker classified as notice")
	}
}

func TestACPReviewSilenceUsesOriginalOperation(t *testing.T) {
	opts := fixtureOptions(t, "silent-event")
	e := fixtureEngine(t, opts, false)
	if err := e.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	m := api.SystemMessage{ID: "memory-review", Source: api.SystemContinuityReview, Review: &api.ReviewEvent{Session: "current", Turn: "latest"}}
	if _, err := e.SubmitSystem(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	waitFor(t, e, func(v api.Snapshot) bool { return v.CanSend && v.Phase == "completed" })
	if v := e.Snapshot(); len(v.Items) != 0 || !v.Quiet {
		t.Fatal("review skip surfaced", v.Quiet, len(v.Items))
	}
}
