package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The shipped Main prompt has to keep the work with the project Agent.
//
// The user narrowed this twice: main commands and accepts, the project Agent does the work,
// and harness self-repair goes the same way. A rule that lives only in a conversation is lost
// on the next session, so the shipped prompt is the artifact that has to carry it, and both
// copies of it - the one in the tree and the one compiled into the binary - have to say it.
func TestMainPromptKeepsTheWorkWithTheProjectAgent(t *testing.T) {
	root := repositoryRoot(t)
	shipped := filepath.Join(root, "presets", "bootstrap", "master", "agent.md")
	embedded := filepath.Join(root, "backend", "internal", "graph", "embedded", "presets", "bootstrap", "master", "agent.md")
	body := readPrompt(t, shipped)
	if other := readPrompt(t, embedded); other != body {
		t.Fatalf("%s and %s disagree; the binary would ship a different rule than the tree read", shipped, embedded)
	}
	for _, want := range []string{
		"## Role boundary",
		"`delegate_work`",
		"`apply_rsi_change`",
		"`read_work_draft`",
		"does not edit that repository's files itself",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the shipped Main prompt does not carry %q, so nothing binds the next session to it", want)
		}
	}
	// The paragraph that used to license self-repair named the action outright. A prompt that
	// still instructs main to run it would contradict the boundary above it.
	if strings.Contains(body, "Pass the same check to `apply_rsi_change`") {
		t.Error("the shipped Main prompt still instructs main to apply its own harness change")
	}
}

func readPrompt(t *testing.T, path string) string {
	t.Helper()
	payload, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(payload)
}
