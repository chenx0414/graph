package graph

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestATimedOutGitCallReportsItStopped(t *testing.T) {
	repo := t.TempDir()
	result := runGitWithin(hangingGit(t, repo), repo, []string{"status"}, nil, nil, nil, 100*time.Millisecond)
	if !result.TimedOut {
		t.Fatalf("a killed git call reports TimedOut, got %+v", result)
	}
	if result.Code == 0 {
		t.Fatalf("a killed git call is not success, got %+v", result)
	}
}

func TestAGitCallThatExitsNonZeroDoesNotClaimATimeout(t *testing.T) {
	repo := t.TempDir()
	script := filepath.Join(repo, "failing-git")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho broken >&2\nexit 7\n"), 0o755); err != nil {
		t.Fatalf("write script: %v", err)
	}
	result := runGitWithin(script, repo, []string{"status"}, nil, nil, nil, 10*time.Second)
	if result.TimedOut {
		t.Fatalf("an ordinary non-zero exit is not a timeout, got %+v", result)
	}
	if result.Code != 7 {
		t.Fatalf("the exit code is preserved, got %+v", result)
	}
	if result.Stderr != "broken" {
		t.Fatalf("stderr is preserved, got %+v", result)
	}
}

func TestACleanTreeDoesNotTurnDirtyWhenGitIsKilled(t *testing.T) {
	repo := t.TempDir()
	if result := Git(repo, []string{"init", "-b", "main"}, nil, nil); result.Code != 0 {
		t.Fatalf("init: %s", result.Stderr)
	}
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("x\n"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if result := Git(repo, []string{"add", "."}, nil, nil); result.Code != 0 {
		t.Fatalf("add: %s", result.Stderr)
	}
	if result := Git(repo, []string{"commit", "-m", "init"}, nil, nil); result.Code != 0 {
		t.Fatalf("commit: %s", result.Stderr)
	}
	status := runGitWithin(hangingGit(t, repo), repo, []string{"status", "--porcelain=v1", "-z", "-u"}, nil, nil, nil, 200*time.Millisecond)
	if !status.TimedOut {
		t.Fatalf("the killed status reports a timeout, got %+v", status)
	}
	if status.Stdout != "" {
		t.Fatalf("a killed call has no output to parse, got %q", status.Stdout)
	}
	if records := parseStatus(status.Stdout); len(records) != 0 {
		t.Fatalf("a killed call yields no status records, got %+v", records)
	}
}

func hangingGit(t *testing.T, dir string) string {
	t.Helper()
	script := filepath.Join(dir, "hanging-git")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nsleep 30\n"), 0o755); err != nil {
		t.Fatalf("write hanging git: %v", err)
	}
	return script
}
