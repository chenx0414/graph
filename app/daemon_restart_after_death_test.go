package main

import (
	"os"
	"os/exec"
	"testing"
)

func TestStartingADaemonAfterTheAdoptedOneDiedReallyStartsIt(t *testing.T) {
	daemon := newScriptedDaemon(daemonAdopted, 4242, nil)
	if err := daemon.start(); err != nil {
		t.Fatalf("start returned %v", err)
	}
	if daemon.startCalls == 0 {
		t.Fatal("start() reported success without launching anything")
	}
}

func TestStartingADaemonAfterTheSupervisedOneDiedReallyStartsIt(t *testing.T) {
	daemon := newScriptedDaemon(daemonLaunchd, 4242, nil)
	if err := daemon.start(); err != nil {
		t.Fatalf("start returned %v", err)
	}
	if daemon.startCalls == 0 {
		t.Fatal("a dead supervised daemon was reported as running")
	}
}

func TestStartingWhileTheOwnedDaemonIsAliveDoesNothing(t *testing.T) {
	// An owned daemon that is alive is one this shell started and that is still
	// running: command and Process both set.
	daemon := newScriptedDaemon(daemonOwned, 0, &exec.Cmd{Process: &os.Process{Pid: os.Getpid()}})
	if err := daemon.start(); err != nil {
		t.Fatalf("start returned %v", err)
	}
	if daemon.startCalls != 0 {
		t.Fatalf("start launched %d daemon(s) beside a live one", daemon.startCalls)
	}
}

// The real daemon with its launch counted, so start()'s own decision is exercised.
type scriptedDaemon struct {
	*daemon
	startCalls int
}

func newScriptedDaemon(phase daemonPhase, adoptedPid int, command *exec.Cmd) *scriptedDaemon {
	scripted := &scriptedDaemon{}
	scripted.daemon = &daemon{
		paths:      Paths{StateDir: "/nonexistent"},
		phase:      phase,
		adoptedPid: adoptedPid,
		command:    command,
		direct:     func() error { scripted.startCalls++; return nil },
	}
	return scripted
}

func TestASecondKillIsHealedToo(t *testing.T) {
	daemon := newScriptedDaemon(daemonAdopted, 4242, nil)
	for round := 1; round <= 3; round++ {
		if err := daemon.start(); err != nil {
			t.Fatalf("round %d: start returned %v", round, err)
		}
		if daemon.startCalls != round {
			t.Fatalf("round %d launched %d daemon(s), want %d", round, daemon.startCalls, round)
		}
	}
}

func TestAnAdoptedPidThatIsGoneNoLongerCountsAsRunning(t *testing.T) {
	daemon := newScriptedDaemon(daemonAdopted, 999999, nil)
	if err := daemon.start(); err != nil {
		t.Fatalf("start returned %v", err)
	}
	if daemon.startCalls != 1 {
		t.Fatal("a vanished adopted pid must not block a launch")
	}
}
