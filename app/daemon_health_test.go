package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAStaleConsoleRecordMakesTheHealthWatchStartADaemon(t *testing.T) {
	paths := Paths{StateDir: t.TempDir()}
	writeConsole(t, paths.StateDir, "http://127.0.0.1:1", 999999)
	fresh := reachableDaemon(t)
	daemon := &countingDaemon{next: daemonRefresh{restart: true, reload: true}, onStart: func() {
		writeConsole(t, paths.StateDir, fresh.URL, 4243)
	}}

	shell := &shell{paths: paths, daemon: daemon}
	if started := shell.healDaemon(); !started {
		t.Fatal("a console record whose daemon is gone must bring a daemon back")
	}
	if got := daemon.starts.Load(); got == 0 {
		t.Fatalf("the shell started %d daemons, want at least one", got)
	}
	if info, ok := paths.ReadConsole(); ok && info.URL == "http://127.0.0.1:1" {
		t.Fatalf("the stale record was left in place: %+v", info)
	}
}

func TestTheHealthWatchLeavesALiveDaemonAlone(t *testing.T) {
	paths := Paths{StateDir: t.TempDir()}
	server := reachableDaemon(t)
	writeConsole(t, paths.StateDir, server.URL, 4242)
	daemon := &countingDaemon{}

	shell := &shell{paths: paths, daemon: daemon}
	if started := shell.healDaemon(); started {
		t.Fatal("a reachable daemon needs no replacement")
	}
	if got := daemon.starts.Load(); got != 0 {
		t.Fatalf("the shell started %d daemons beside a live one", got)
	}
}

func TestHealingReportsTheUrlTheDaemonCameUpOn(t *testing.T) {
	paths := Paths{StateDir: t.TempDir()}
	writeConsole(t, paths.StateDir, "http://127.0.0.1:1", 999999)
	fresh := reachableDaemon(t)
	daemon := &countingDaemon{next: daemonRefresh{restart: true, reload: true}, onStart: func() {
		writeConsole(t, paths.StateDir, fresh.URL, 4243)
	}}

	shell := &shell{paths: paths, daemon: daemon}
	if url := shell.healConsole(); url != fresh.URL {
		t.Fatalf("healing returned %q, want the new daemon %q", url, fresh.URL)
	}
}

// reachableDaemon is a server that answers the console endpoint, so a test can
func reachableDaemon(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/conversations" {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(server.Close)
	return server
}

func TestRepeatedHealthTicksDoNotTouchALiveDaemon(t *testing.T) {
	paths := Paths{StateDir: t.TempDir()}
	server := reachableDaemon(t)
	writeConsole(t, paths.StateDir, server.URL, 4242)
	daemon := &countingDaemon{}

	shell := &shell{paths: paths, daemon: daemon}
	for tick := 0; tick < 5; tick++ {
		if shell.healDaemon() {
			t.Fatalf("tick %d healed a daemon that was answering", tick)
		}
	}
	if got := daemon.starts.Load() + daemon.restarts.Load(); got != 0 {
		t.Fatalf("five ticks beside a live daemon touched it %d time(s)", got)
	}
}
