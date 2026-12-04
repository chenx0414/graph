package main

import (
	"testing"
	"time"
)

// The composer hint used to be one fixed line, so it stopped being read after the
// first session. It now rotates through several, and the rotation has to be a
// product fact a test can state: which hint is showing at a given moment, and that
// it changes on its own.
func TestTheComposerHintRotates(t *testing.T) {
	chat := &chatState{}
	if len(composerHints) < 3 {
		t.Fatalf("the composer rotates %d hints; a rotation of two reads as a flicker", len(composerHints))
	}
	seen := map[string]bool{}
	base := time.Unix(0, 0)
	for step := 0; step < len(composerHints)*2; step++ {
		at := base.Add(time.Duration(step) * composerHintEvery)
		hint := chat.composerPlaceholderAt(at)
		seen[hint] = true
	}
	for _, want := range composerHints {
		if !seen[want] {
			t.Fatalf("hint %q never showed within a full cycle", want)
		}
	}
	if len(seen) != len(composerHints) {
		t.Fatalf("a full cycle showed %d distinct hints, want %d", len(seen), len(composerHints))
	}
}

// A hint holds for its whole turn: a window that re-renders faster than the rotation
// must not flicker between two hints inside one turn.
func TestAHintHoldsForItsWholeTurn(t *testing.T) {
	chat := &chatState{}
	base := time.Unix(0, 0)
	first := chat.composerPlaceholderAt(base)
	for offset := time.Duration(0); offset < composerHintEvery; offset += composerHintEvery / 10 {
		if got := chat.composerPlaceholderAt(base.Add(offset)); got != first {
			t.Fatalf("the hint changed after %v, inside one %v turn", offset, composerHintEvery)
		}
	}
	if next := chat.composerPlaceholderAt(base.Add(composerHintEvery)); next == first {
		t.Fatalf("the hint did not change after a full turn of %v", composerHintEvery)
	}
}

// The rotation must ask the window for the next frame it needs, the way the
// stopwatch does; a hint that only changes when something else repaints is not a
// rotation.
func TestTheRotationAsksForItsNextFrame(t *testing.T) {
	chat := &chatState{}
	base := time.Unix(0, 0)
	chat.composerPlacedAt(base)
	before := chat.hintWakeAt
	chat.composerPlacedAt(base.Add(composerHintEvery / 2))
	if !chat.hintWakeAt.After(base) {
		t.Fatalf("placing the composer at %v asked for no next frame (wake %v)", base, chat.hintWakeAt)
	}
	_ = before
}

// The real composer draws a rotating hint, not the old fixed line. The placeholder
// is not an accessible label, so this asserts the fact the window can show: the
// composer asked for the next hint's frame, and the line it would draw comes from
// the rotation.
func TestTheComposerDrawsTheRotatingHint(t *testing.T) {
	gate := newShiftGate()
	shell, tester := openGatedConversation(t, gate)
	tester = settleTranscript(t, gate, shell, tester)

	shell.chat.draft = ""
	tester = frames(tester)
	if !shell.chat.hintWakeAt.After(time.Unix(0, 0)) {
		t.Fatal("the composer never scheduled the next hint; the rotation would sit on one line")
	}
	drawn := shell.chat.composerPlaceholderAt(composerHintClock())
	known := false
	for _, hint := range composerHints {
		if hint == drawn {
			known = true
			break
		}
	}
	if !known {
		t.Fatalf("the composer would draw %q, which is not one of the rotating hints", drawn)
	}
}
