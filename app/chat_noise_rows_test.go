package main

import (
	"testing"
)

// The conversation is for the user and the Agent. RSI reload notes, background
// notices and activity lines are operational chatter: they must not sit between
// the two voices as their own full-width rows. A round with no final answer is
// the case that leaked - a reload note and an activity line appeared as if the
// Agent had said them.
func TestOnlyTheUserAndTheAgentSpeakInTheConversation(t *testing.T) {
	chat := &chatState{messages: []transcriptMessage{
		{ID: "u1", Role: "user", Kind: "chat", Text: "帮我跑一下测试", State: "delivered", CreatedAt: 1_000_000},
		{ID: "r1", Role: "system", Kind: "rsi", Text: "### RSI 已提交：foo\n\n- 问题：bar", State: "done", CreatedAt: 1_001_000},
		{ID: "n1", Role: "system", Kind: "notice", Text: "这一轮被重载打断：上游没有回复", State: "done", CreatedAt: 1_002_000},
		{ID: "a0", Role: "activity", Kind: "activity", Text: "先查看仓库结构", State: "done", CreatedAt: 1_003_000},
	}}
	tester := frames(newTester(chat.view, 900, 700))
	for _, chatter := range []string{"RSI 已提交", "这一轮被重载打断", "先查看仓库结构"} {
		if tester.HasText(chatter) {
			t.Fatalf("%q must not be its own conversation row, texts %q", chatter, tester.Texts())
		}
	}
	if !tester.HasText("帮我跑一下测试") {
		t.Fatalf("the user message stays, texts %q", tester.Texts())
	}
	if !tester.HasText("思考与工具调用") {
		t.Fatalf("the operating notes fold away instead of disappearing, texts %q", tester.Texts())
	}
}

// Folding them is allowed; hiding them is allowed. Losing them is not: the same
// rows must still be reachable inside the folded steps, so a reader can find out
// what happened behind an answer.
func TestTheOperationalChatterStaysReachableInsideTheSteps(t *testing.T) {
	chat := &chatState{messages: []transcriptMessage{
		{ID: "u1", Role: "user", Kind: "chat", Text: "帮我跑一下测试", State: "delivered", CreatedAt: 1_000_000},
		{ID: "r1", Role: "system", Kind: "rsi", Text: "### RSI 已提交：foo", State: "done", CreatedAt: 1_001_000},
		{ID: "a1", Role: "assistant", Kind: "chat", Text: "全部通过。", State: "done", CreatedAt: 1_010_000},
	}}
	tester := frames(newTester(chat.view, 900, 700))
	if !tester.HasText("思考与工具调用") && !tester.HasText("全部通过。") {
		t.Fatalf("either the steps fold or the answer shows, texts %q", tester.Texts())
	}
	if tester.HasText("RSI 已提交") {
		if err := tester.Click("思考与工具调用"); err != nil {
			t.Fatalf("open the folded steps: %v", err)
		}
		frames(tester)
		if !tester.HasText("RSI 已提交") {
			t.Fatalf("the note is reachable inside the folded steps, texts %q", tester.Texts())
		}
	}
}

// The same concept keeps one name. A round with a final answer folds under
// 思考与工具调用; a round still running (or interrupted) showed only "用时 29s",
// which names nothing. A reader should not have to learn two labels.
func TestTheStepsFoldUnderOneNameInEveryRound(t *testing.T) {
	noAnswer := &chatState{messages: []transcriptMessage{
		{ID: "u1", Role: "user", Kind: "chat", Text: "跑测试", State: "delivered", CreatedAt: 1_000_000},
		{ID: "t1", Role: "tool", Kind: "tool", Text: "bash: ls", State: "done",
			Data: transcriptMessageData{Tool: "bash", ToolCallID: "c1"}, CreatedAt: 1_001_000},
		{ID: "t2", Role: "tool", Kind: "tool", Text: "bash: pwd", State: "done",
			Data: transcriptMessageData{Tool: "bash", ToolCallID: "c2"}, CreatedAt: 1_030_000},
	}}
	texts := frames(newTester(noAnswer.view, 900, 700)).Texts()
	joined := ""
	for _, text := range texts {
		joined += text + "\n"
	}
	if !containsText(texts, "思考与工具调用") {
		t.Fatalf("the running round's steps carry the same name, texts %q", joined)
	}
	if containsExactText(texts, "用时 29s") {
		t.Fatalf("the bare duration names nothing, texts %q", joined)
	}
}

func containsText(texts []string, want string) bool {
	for _, text := range texts {
		if len(text) >= len(want) && containsSubstring(text, want) {
			return true
		}
	}
	return false
}

func containsExactText(texts []string, want string) bool {
	for _, text := range texts {
		if text == want {
			return true
		}
	}
	return false
}

func containsSubstring(text, want string) bool {
	for start := 0; start+len(want) <= len(text); start++ {
		if text[start:start+len(want)] == want {
			return true
		}
	}
	return false
}

// Loading older messages gives the round above the viewport its final answer.
// The fold that gathers its steps must keep its key across that change, or the
// list loses its anchor and the reader is thrown to the top of the transcript.
func TestTheStepsFoldKeepsItsKeyWhenTheAnswerArrives(t *testing.T) {
	step := transcriptMessage{ID: "a0", Role: "activity", Kind: "activity", Text: "先看结构", State: "done", CreatedAt: 1_001_000}
	user := transcriptMessage{ID: "u1", Role: "user", Kind: "chat", Text: "跑测试", State: "delivered", CreatedAt: 1_000_000}
	withoutAnswer := chatFoldRows([]transcriptRun{
		{tools: false, messages: []transcriptMessage{user}},
		{tools: false, messages: []transcriptMessage{step}},
	})
	withAnswer := chatFoldRows([]transcriptRun{
		{tools: false, messages: []transcriptMessage{user}},
		{tools: false, messages: []transcriptMessage{step}},
		{tools: false, messages: []transcriptMessage{{ID: "a1", Role: "assistant", Kind: "chat", Text: "通过了。", State: "done", CreatedAt: 1_010_000}}},
	})
	if len(withoutAnswer) != 2 || withoutAnswer[1].kind != "fold" {
		t.Fatalf("the running round folds its steps, got %+v", withoutAnswer)
	}
	if len(withAnswer) != 3 || withAnswer[1].kind != "fold" {
		t.Fatalf("the answered round folds its steps, got %+v", withAnswer)
	}
	if withoutAnswer[1].key != withAnswer[1].key {
		t.Fatalf("the fold changes its key when the answer arrives: %q -> %q", withoutAnswer[1].key, withAnswer[1].key)
	}
}
