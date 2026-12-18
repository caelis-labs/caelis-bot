package caelis

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
)

func TestRetainedOwnerPreservesResidentConfigurationWithoutRebinding(t *testing.T) {
	reads := 0
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/api/control/v1/sessions/main/profile" {
			t.Errorf("inactive owner attempted resident mutation or configuration access: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		reads++
		writeFixture(w, json.RawMessage(`{"session_id":"main","principal_id":"owner",
			"profile":{"execution":"workspace-write","instructions":"original-bot-instructions","tools_version":"original-bot-tools"}}`))
	})
	if err := s.saveLocked(); err != nil {
		t.Fatal(err)
	}
	w, err := NewRetainedWorkOwner(Options{Directory: filepath.Dir(s.path)})
	if err != nil {
		t.Fatal(err)
	}
	w.engine.client = s.client
	if err = w.engine.ensureSession(t.Context(), s.client); err != nil {
		t.Fatal(err)
	}
	if reads != 1 || value(w.engine.state.Session.Profile.ToolsVersion) != "original-bot-tools" || len(w.engine.profile.Tools) != 0 {
		t.Fatal("inactive Bot configuration or catalog changed")
	}
}
