package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAFreshMachineGetsAConfigBeforeTheDaemonStarts(t *testing.T) {
	root := t.TempDir()
	paths := Paths{StateDir: filepath.Join(root, "state"), ConfigPath: filepath.Join(root, "graph.config.json")}
	if err := paths.seedConfig(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(paths.ConfigPath)
	if err != nil {
		t.Fatalf("a first run must leave a config for the provider page to read: %v", err)
	}
	var document map[string]any
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatalf("the seeded config is not JSON: %v %s", err, raw)
	}
	if document["firstRun"] != true {
		t.Fatalf("the seeded config marks the first run, got %v", document["firstRun"])
	}
	if _, ok := document["models"]; !ok {
		t.Fatalf("the seeded config needs a models section, got %s", raw)
	}

	// A config the user already edited is never replaced.
	if err := os.WriteFile(paths.ConfigPath, []byte(`{"version":1,"revision":7}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := paths.seedConfig(); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(paths.ConfigPath)
	if string(raw) != `{"version":1,"revision":7}` {
		t.Fatalf("seeding overwrote an existing config: %s", raw)
	}
}

func TestStartingTheDaemonCreatesTheStateDirectoryOnAFreshMachine(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "fake-daemon")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(root, "state")
	d := newDaemon(Paths{StateDir: stateDir, DaemonBin: script})
	if err := d.startDirectly(); err != nil {
		t.Fatalf("a fresh machine must be able to start the daemon: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(stateDir, "daemon-shell.log")); err == nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s was not created before the log file", stateDir)
}
