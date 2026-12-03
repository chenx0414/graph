package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// The measured failure: the gate asked /api/app/activity with only the session
// cookie. That endpoint requires the app bridge token, so every answer was 403 and
// the error read as "nothing is running". Both ensureDaemon branches then acted:
// refresh replaced the daemon, and the else branch booted one out — under the turn
// that was running.
func TestTheGateReadsActivityWithTheBridgeToken(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-graph-app-token") != "bridge-token" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"code":"forbidden","message":"App bridge token required"}`))
			return
		}
		_, _ = w.Write([]byte(`{"active":1}`))
	}))
	defer server.Close()

	activity := daemonActivity{
		console:  func() string { return server.URL },
		token:    func() string { return "session-token" },
		appToken: func() string { return "bridge-token" },
		client:   func(address, token string) apiClient { return newAPIClient(address, token) },
	}
	if !activity.HasActiveOperation() {
		t.Fatal("a 403 read as idle: the gate would restart the daemon under the turn")
	}
}

// The else branch of ensureDaemon is the bootout path. A running turn must hold it
// back just as the restart branch is held back.
func TestTheBootoutBranchWaitsForTheRunningTurn(t *testing.T) {
	activity := &activityThatChanges{}
	activity.busy.Store(true)
	gate := newReloadGate(activity, func(string) error { return nil })

	booted := 0
	boot := func() error { booted++; return nil }
	if gate.start(boot) {
		t.Fatal("the bootout branch ran while a turn was active")
	}
	if booted != 0 {
		t.Fatalf("bootout ran %d time(s) under a running turn", booted)
	}
	activity.busy.Store(false)
	if !gate.start(boot) {
		t.Fatal("the held bootout must run once the turn settles")
	}
	if booted != 1 {
		t.Fatalf("bootout ran %d time(s) after settle, want exactly 1", booted)
	}
}
