package main

import "testing"

func TestTheNextPageIsAskedForBeforeTheReaderReachesTheEdge(t *testing.T) {
	cases := []struct {
		name           string
		first, last    int
		settle         int
		loading, wants bool
	}{
		{name: "eight rows from the top", first: 8, last: 20, wants: true},
		{name: "at the very top", first: 0, last: 20, wants: true},
		{name: "nine rows from the top", first: 9, last: 20, wants: false},
		{name: "nothing built yet", first: 0, last: -1, wants: false},
		{name: "a page is already in flight", first: 3, last: 20, loading: true, wants: false},
		{name: "the list is still settling after a page", first: 3, last: 20, settle: 2, wants: false},
	}
	for _, test := range cases {
		if got := historyDue(test.first, test.last, test.settle, test.loading); got != test.wants {
			t.Fatalf("%s: historyDue = %v, want %v", test.name, got, test.wants)
		}
	}
}

func TestTheFoldAtTheTopKeepsItsPlaceAcrossAnOlderPage(t *testing.T) {
	user := func(id string, seq int64) transcriptMessage {
		return transcriptMessage{ID: id, Seq: seq, Role: "user", Kind: "chat", Text: id, State: "delivered", CreatedAt: seq}
	}
	activity := func(id string, seq int64) transcriptMessage {
		return transcriptMessage{ID: id, Seq: seq, Role: "activity", Kind: "activity", Text: id, State: "done", CreatedAt: seq}
	}
	answer := func(id string, seq int64) transcriptMessage {
		return transcriptMessage{ID: id, Seq: seq, Role: "assistant", Kind: "chat", Text: id, State: "done", CreatedAt: seq}
	}
	// What the window shows before older messages arrive: the top round is the
	// newest one and it has no answer yet.
	before := chatFoldRows(groupRuns([]transcriptMessage{
		user("u2", 20), activity("a2", 21),
	}))
	topKey := before[len(before)-1].key
	found := false
	for _, row := range before {
		if row.kind == "fold" && row.key == topKey {
			found = true
		}
	}
	if !found {
		t.Fatalf("the running round folds its steps, got %+v", before)
	}

	// The older page arrives and the same round also finishes.
	after := chatFoldRows(groupRuns([]transcriptMessage{
		user("u1", 10), activity("a1", 11), answer("r1", 12),
		user("u2", 20), activity("a2", 21), answer("r2", 22),
	}))
	for _, row := range after {
		if row.key == topKey && row.kind == "fold" {
			return
		}
	}
	t.Fatalf("the fold %q lost its identity after an older page loaded: %+v", topKey, after)
}
