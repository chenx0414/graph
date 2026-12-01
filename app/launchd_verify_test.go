package main

import (
	"errors"
	"testing"
)

// The measured failure: launchctl bootstrap returned success, the job's own state
// read "not running", and the shell believed a daemon was on its way. It then waited
// 160x250ms for a console record that could never appear. A launch that is not
// verified is not a launch.
func TestASupervisedLaunchThatLeavesTheJobDownFails(t *testing.T) {
	plan := &scriptedLaunchctl{jobRuns: false, daemonAnswers: false}
	daemon := &daemon{paths: Paths{StateDir: "/nonexistent"}, phase: daemonStopped,
		launch: plan.launch, verifyLaunch: plan.verify, direct: plan.direct}

	// The job never ran, so the supervised path must not be accepted: start() has to
	// fall back and launch the daemon itself, which is what brings the window back.
	if err := daemon.start(); err != nil {
		t.Fatalf("the fallback launch failed: %v", err)
	}
	if plan.directCalls != 1 {
		t.Fatalf("a job left in state not running must fall back to a direct launch, got %d", plan.directCalls)
	}
}

// When the job really does come up, the supervised path is kept: it is the one that
// survives a logout.
func TestASupervisedLaunchThatReallyRunsIsKept(t *testing.T) {
	plan := &scriptedLaunchctl{jobRuns: true, daemonAnswers: true}
	daemon := &daemon{paths: Paths{StateDir: "/nonexistent"}, phase: daemonStopped,
		launch: plan.launch, verifyLaunch: plan.verify, direct: plan.direct}

	if err := daemon.start(); err != nil {
		t.Fatalf("start returned %v", err)
	}
	if plan.directCalls != 0 {
		t.Fatal("a working supervised launch must not also start a second daemon")
	}
}

// scriptedLaunchctl models launchctl and the daemon it is asked to run.
type scriptedLaunchctl struct {
	jobRuns       bool
	daemonAnswers bool
	directCalls   int
}

func (p *scriptedLaunchctl) launch() error { return nil }

func (p *scriptedLaunchctl) verify() error {
	if p.jobRuns || p.daemonAnswers {
		return nil
	}
	return errors.New("job left in state not running")
}

func (p *scriptedLaunchctl) direct() error { p.directCalls++; return nil }
