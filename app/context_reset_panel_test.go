package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// trajectoryFromWire decodes the payload the daemon really sends, so a field the
// console does not know about yet shows up as a missing value instead of a
// compile error: the test then fails on what a user would see.
func trajectoryFromWire(t *testing.T, payload string) *conversationTrajectory {
	t.Helper()
	var data *conversationTrajectory
	if err := json.Unmarshal([]byte(payload), &data); err != nil {
		t.Fatalf("decode the trajectory payload: %v", err)
	}
	return data
}

// After /new the card must say so, instead of either an empty panel or the old
// occupancy. An empty panel reads as "this app broke"; a percentage reads as
// "the reset did nothing".
func TestContextOverviewSaysTheContextWasResetInsteadOfShowingNothing(t *testing.T) {
	data := trajectoryFromWire(t, `{
		"conversationId":"c1","taskId":"t1",
		"totals":{"context":{"lastTokens":0,"peakTokens":120000,"resetAt":1700000000000}},
		"composition":{"systemPrompt":7512,"toolDefinitions":7019}
	}`)
	tester := contextTruthCard(data, "deepseek/deepseek-v4.1-flash")
	texts := strings.Join(tester.Texts(), "\n")
	if !tester.HasText("上下文已重置") {
		t.Fatalf("a reset context must say so, texts %q", texts)
	}
	for _, leftover := range []string{"上下文已用", "暂无真实上下文数据", "≈131.1k", "33.4%", "助手消息"} {
		if tester.HasText(leftover) {
			t.Fatalf("a reset context must not show %q, texts %q", leftover, texts)
		}
	}
}

// The same card without a reset keeps the honest empty state: nothing measured
// is not the same fact as "cleared on purpose".
func TestContextOverviewStillReportsNoDataWhenNothingWasEverMeasured(t *testing.T) {
	data := trajectoryFromWire(t, `{
		"conversationId":"c1","taskId":"t1",
		"totals":{"context":{"lastTokens":0,"peakTokens":0}}
	}`)
	tester := contextTruthCard(data, "deepseek/deepseek-v4.1-flash")
	texts := strings.Join(tester.Texts(), "\n")
	if !tester.HasText("暂无真实上下文数据") {
		t.Fatalf("a conversation that never measured occupancy keeps the empty state, texts %q", texts)
	}
	if tester.HasText("上下文已重置") {
		t.Fatalf("the empty state must not claim a reset nobody asked for, texts %q", texts)
	}
}

// A measured context keeps the real numbers even when the conversation has a
// reset in its past: the newest round is what the card reports.
func TestContextOverviewShowsTheNewRoundAfterAReset(t *testing.T) {
	data := trajectoryFromWire(t, `{
		"conversationId":"c1","taskId":"t1",
		"totals":{"context":{"lastTokens":5000,"peakTokens":120000,"resetAt":1700000000000}},
		"composition":{"systemPrompt":7512,"toolDefinitions":7019}
	}`)
	tester := contextTruthCard(data, "deepseek/deepseek-v4.1-flash")
	texts := strings.Join(tester.Texts(), "\n")
	if !tester.HasText("上下文已用") || !tester.HasText("5.0k") {
		t.Fatalf("the first round after a reset reports its own occupancy, texts %q", texts)
	}
	if tester.HasText("上下文已重置") {
		t.Fatalf("a measured round must not hide behind the reset notice, texts %q", texts)
	}
}
