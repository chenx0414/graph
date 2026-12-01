package main

import (
	"sync/atomic"
	"testing"
)

// activityThatChanges reports busy until it is told otherwise, so a test can model
// a gate that was armed by a misread and then cleared.
type activityThatChanges struct {
	busy atomic.Bool
}

func (a *activityThatChanges) HasActiveOperation() bool { return a.busy.Load() }

func TestAnArmedGateRetriesOnceActivityClears(t *testing.T) {
	activity := &activityThatChanges{}
	activity.busy.Store(true)
	gate := newReloadGate(activity, func(string) error { return nil })

	ran := 0
	act := func() error { ran++; return nil }
	if gate.run("daemon-start", act) {
		t.Fatal("the action must be held while work is in flight")
	}
	if !gate.pending() {
		t.Fatal("the held action must be remembered")
	}
	if ran != 0 {
		t.Fatalf("the action ran %d time(s) while busy", ran)
	}

	activity.busy.Store(false)
	if !gate.run("daemon-start", act) {
		t.Fatal("the held action must run once the work settles")
	}
	if ran != 1 {
		t.Fatalf("the action ran %d time(s), want exactly 1", ran)
	}
	if gate.pending() {
		t.Fatal("a served action is no longer pending")
	}
}

func TestAServedActionDoesNotRunTwice(t *testing.T) {
	activity := &activityThatChanges{}
	gate := newReloadGate(activity, func(string) error { return nil })

	ran := 0
	act := func() error { ran++; return nil }
	gate.run("daemon-start", act)
	gate.run("daemon-start", act)
	if ran != 1 {
		t.Fatalf("the action ran %d time(s), want 1", ran)
	}
}
