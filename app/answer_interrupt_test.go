package main

import (
	"testing"
)

// A reply that was cut off must say so. Before this, an interrupted answer looked
// exactly like one that finished: the stopwatch said 已用时 and nothing else, so the
// only way to learn the answer was incomplete was to notice what was missing.
func TestAnInterruptedAnswerSaysItWasInterrupted(t *testing.T) {
	for _, state := range []string{"cancelled", "interrupted", "stopped"} {
		message := transcriptMessage{ID: "a1", Seq: 2, Role: "assistant", Kind: "chat", Text: "答了一半", State: state}
		chat := &chatState{messages: []transcriptMessage{
			{ID: "u1", Seq: 1, Role: "user", Kind: "chat", Text: "问题"},
			message,
		}}
		if !messageInterrupted(message) {
			t.Fatalf("state %q is not read as interrupted", state)
		}
		label := chat.answerStateLabel(message)
		if label != "已中断" {
			t.Fatalf("state %q drew %q, want 已中断", state, label)
		}
	}
}

// A finished answer and a running one keep the labels they had: the new state is
// only for the case that was invisible before.
func TestTheOtherAnswerStatesKeepTheirLabels(t *testing.T) {
	finished := transcriptMessage{ID: "a1", Seq: 2, Role: "assistant", Kind: "chat", Text: "答完了", State: "settled"}
	running := transcriptMessage{ID: "a2", Seq: 3, Role: "assistant", Kind: "chat", Text: "正在写", State: "running"}
	failed := transcriptMessage{ID: "a3", Seq: 4, Role: "assistant", Kind: "chat", Text: "出错了", State: "failed"}
	chat := &chatState{}
	if got := chat.answerStateLabel(finished); got != "" {
		t.Fatalf("a finished answer says %q; it must say nothing", got)
	}
	if got := chat.answerStateLabel(running); got != "" {
		t.Fatalf("a running answer says %q; the stopwatch already says it is running", got)
	}
	if got := chat.answerStateLabel(failed); got != "已失败" {
		t.Fatalf("a failed answer says %q, want 已失败", got)
	}
	if messageInterrupted(finished) || messageInterrupted(running) || messageInterrupted(failed) {
		t.Fatal("only an interrupted answer counts as interrupted")
	}
}

// Retry is offered exactly where it can work: an interrupted answer, with the user
// message that started the round still on hand to send again.
func TestRetryIsOfferedForAnInterruptedAnswer(t *testing.T) {
	user := transcriptMessage{ID: "u1", Seq: 1, Role: "user", Kind: "chat", Text: "  重跑一次  "}
	answer := transcriptMessage{ID: "a1", Seq: 2, Role: "assistant", Kind: "chat", Text: "断了", State: "cancelled"}
	chat := &chatState{messages: []transcriptMessage{user, answer}}

	text, ok := chat.retryTextFor(answer)
	if !ok {
		t.Fatal("an interrupted answer with its user message on hand must offer a retry")
	}
	if text != "重跑一次" {
		t.Fatalf("retry would send %q, want the user message's text without its padding", text)
	}

	// No user message in the round: there is nothing to send again.
	orphan := &chatState{messages: []transcriptMessage{answer}}
	if _, ok := orphan.retryTextFor(answer); ok {
		t.Fatal("an answer with no user message must not offer a retry")
	}

	// A finished answer is not retryable: nothing was lost.
	settled := transcriptMessage{ID: "a2", Seq: 3, Role: "assistant", Kind: "chat", Text: "好了", State: "settled"}
	done := &chatState{messages: []transcriptMessage{user, settled}}
	if _, ok := done.retryTextFor(settled); ok {
		t.Fatal("a finished answer must not offer a retry")
	}
}

// The label reaches the screen through the row the transcript draws, not only
// through a helper a test can call.
func TestTheInterruptedLabelIsDrawnInTheTranscript(t *testing.T) {
	gate := newShiftGate()
	shell, tester := openGatedConversation(t, gate)
	tester = settleTranscript(t, gate, shell, tester)

	shell.chat.messages = append(shell.chat.messages, transcriptMessage{
		ID: "cut", Seq: 999, Role: "assistant", Kind: "chat", Text: "这一条被中断了", State: "cancelled",
	})
	tester = frames(tester)
	if !tester.HasText("已中断") {
		t.Fatalf("the transcript does not show the interruption; texts %q", tester.Texts())
	}
	if !tester.HasText("重试") {
		t.Fatalf("the transcript does not offer a retry; texts %q", tester.Texts())
	}
}

// The state word must not resize the answer: it goes on the stopwatch line, which
// already reserves its height, so nothing below it moves when an answer is cut off.
func TestTheStateLabelDoesNotResizeTheAnswerRow(t *testing.T) {
	// A real answer carries when it started and how long it ran, which is what the
	// stopwatch reads. Without them neither state draws a stopwatch and the row
	// heights differ for a reason that has nothing to do with the state word.
	interrupted := transcriptMessage{ID: "a1", Seq: 2, Role: "assistant", Kind: "chat", Text: "答了一半", State: "cancelled", CreatedAt: 1, DurationMs: 1200}
	finished := transcriptMessage{ID: "a1", Seq: 2, Role: "assistant", Kind: "chat", Text: "答了一半", State: "settled", CreatedAt: 1, DurationMs: 1200}
	chat := &chatState{messages: []transcriptMessage{
		{ID: "u1", Seq: 1, Role: "user", Kind: "chat", Text: "问题"},
		interrupted,
	}}
	withLabel := frames(newTester(chat.view, 720, 480))
	labelRect, hasLabel := withLabel.Find("已中断")
	if !hasLabel {
		t.Fatalf("the interrupted answer drew no state word; texts %q", withLabel.Texts())
	}

	chat.messages[1] = finished
	withoutLabel := frames(newTester(chat.view, 720, 480))
	if _, stillThere := withoutLabel.Find("已中断"); stillThere {
		t.Fatal("a finished answer still shows the interruption word")
	}
	// The message text keeps its box: the state word sits beside the stopwatch, so
	// adding it moves nothing.
	body, ok := withLabel.Find("答了一半")
	bodyAfter, okAfter := withoutLabel.Find("答了一半")
	if ok != okAfter {
		t.Fatalf("the answer body appeared or vanished with the state: %v -> %v", ok, okAfter)
	}
	if ok && body.Y != bodyAfter.Y {
		t.Fatalf("the state word moved the answer body %.1f -> %.1f", bodyAfter.Y, body.Y)
	}
	_ = labelRect
}
