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
	if gate.start(act) {
		t.Fatal("the action must be held while work is in flight")
	}
	if !gate.pending() {
		t.Fatal("the held action must be remembered")
	}
	if ran != 0 {
		t.Fatalf("the action ran %d time(s) while busy", ran)
	}

	activity.busy.Store(false)
	if !gate.start(act) {
		t.Fatal("the held action must run once the work settles")
	}
	if ran != 1 {
		t.Fatalf("the action ran %d time(s), want exactly 1", ran)
	}
	if gate.pending() {
		t.Fatal("a served action is no longer pending")
	}
}

// The other side of the same rule: a replacement keyed to one target runs once,
// because replacing the same build twice is wasted work, not a second occasion.
func TestAKeyedActionRunsOnlyOnce(t *testing.T) {
	activity := &activityThatChanges{}
	gate := newReloadGate(activity, func(string) error { return nil })

	ran := 0
	act := func() error { ran++; return nil }
	gate.buildOnce("build-1", act)
	gate.buildOnce("build-1", act)
	if ran != 1 {
		t.Fatalf("the keyed action ran %d time(s), want 1", ran)
	}
}

// The measured failure: the first daemon start after launch set served to the action
// name, so every later start was refused before it ran — the same key had "already
// been served". A daemon that dies three times needs three launches, not one.
func TestStartingADaemonWorksEveryTimeItIsNeeded(t *testing.T) {
	activity := &activityThatChanges{}
	gate := newReloadGate(activity, func(string) error { return nil })

	ran := 0
	act := func() error { ran++; return nil }
	for round := 1; round <= 3; round++ {
		if !gate.start(act) {
			t.Fatalf("round %d: the daemon start was skipped", round)
		}
		if ran != round {
			t.Fatalf("round %d: %d launches, want %d", round, ran, round)
		}
	}
}

// The reload side keeps its meaning: one build is replaced once, and polling the same
// stamp again does not replace it a second time.
func TestOneBuildIsReloadedOnlyOnce(t *testing.T) {
	activity := &activityThatChanges{}
	gate := newReloadGate(activity, func(string) error { return nil })

	ran := 0
	act := func() error { ran++; return nil }
	key := "Graph|stamp-1"
	if !gate.buildOnce(key, act) {
		t.Fatal("the first replacement of a build must run")
	}
	if gate.buildOnce(key, act) {
		t.Fatal("the same build must not be replaced twice")
	}
	if ran != 1 {
		t.Fatalf("the build was replaced %d time(s), want 1", ran)
	}
}

// A different build is a different replacement, so it runs even though the previous
// one was served.
func TestANewBuildIsReloadedAfterThePreviousOne(t *testing.T) {
	activity := &activityThatChanges{}
	gate := newReloadGate(activity, func(string) error { return nil })

	ran := 0
	act := func() error { ran++; return nil }
	gate.buildOnce("Graph|stamp-1", act)
	if !gate.buildOnce("Graph|stamp-2", act) {
		t.Fatal("a new build must be replaced even though the last one was")
	}
	if ran != 2 {
		t.Fatalf("two builds were replaced %d time(s), want 2", ran)
	}
}
