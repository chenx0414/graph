package graph

import (
	"path/filepath"
	"testing"
)

// streamFixture writes the rows the real daemon writes, so a test states the
// lifecycle instead of trusting a helper: one conversation, one operation in a
// given state, and the deltas the adapter published for it.
func streamFixture(t *testing.T, operationState string, settled bool, deltas []string) (*TaskStore, string) {
	t.Helper()
	store := openTaskStore(t, filepath.Join(t.TempDir(), "graph.sqlite"))
	t.Cleanup(store.Close)
	conversationID := newUUID()
	operationID := newUUID()
	exec := func(query string, args ...any) {
		if _, err := store.Db.Exec(query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	exec(`INSERT INTO projects(id,root,grants) VALUES('p1','/tmp/p1','[]')`)
	exec(`INSERT INTO tasks(id,project_id,request,created_seq,phase,conversation_id)
        VALUES('task-1','p1','r',1,'chatting',?)`, conversationID)
	exec(`INSERT INTO conversations(id,project_id,workspace_project_id,anchor_task_id,title,created_seq,created_at,role)
        VALUES(?,NULL,'p1','task-1','c',1,?,?)`, conversationID, NowMillis(), "global")
	// A turn still running has no settled_at, not a zero: the store writes NULL and
	// the query distinguishes the two, so a fixture that wrote 0 would test a state
	// the daemon never produces.
	var settledAt any
	if settled {
		settledAt = NowMillis()
	}
	exec(`INSERT INTO nodes(task_id,id,spec) VALUES('task-1','node','{"role":"implementer","action":"implement"}')`)
	exec(`INSERT INTO instances(id,task_id,node_id,model) VALUES('inst','task-1','node','m')`)
	exec(`INSERT INTO operations(id,task_id,node_id,instance_id,generation,spec,state,reserved,worker_active,dispatched_at,settled_at)
        VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		operationID, "task-1", "node", "inst", 1, "{}", operationState, 0, 0, NowMillis(), settledAt)
	for index, delta := range deltas {
		PublishConversationDelta(store, PiAdapterConversationDelta{
			TaskId: "task-1", ConversationId: conversationID, OperationId: operationID,
			EntryId: "entry-1", PartId: "0", Ordinal: index,
			Delta: delta, Text: joinDeltas(deltas[:index+1]), Length: runeLen(joinDeltas(deltas[:index+1])),
		})
	}
	return store, conversationID
}

func joinDeltas(parts []string) string {
	out := ""
	for _, part := range parts {
		out += part
	}
	return out
}

func runeLen(text string) int {
	count := 0
	for range text {
		count++
	}
	return count
}

// While a turn streams, the deltas it published must be readable, in the order they
// arrived. The old query asked for an operation state the daemon never sets during a
// stream (it is not_sent, then succeeded), so this answered nothing and the window
// could only show the reply once it was complete.
func TestStreamDeltasAreReadableWhileTheTurnRuns(t *testing.T) {
	store, conversationID := streamFixture(t, "not_sent", false, []string{"第一段", "第二段", "第三段"})

	streams := ConversationStreams(store, conversationID)
	if len(streams) != 1 {
		t.Fatalf("a running turn published 3 deltas and answers %d stream(s): %+v", len(streams), streams)
	}
	if streams[0].Text != "第一段第二段第三段" {
		t.Fatalf("the stream carries %q, want the three deltas joined in order", streams[0].Text)
	}
}

// A settled turn keeps nothing: the complete message is in the transcript, and the
// deltas that built it would draw the same text twice.
func TestASettledTurnKeepsNoStream(t *testing.T) {
	for _, state := range []string{"succeeded", "failed", "abandoned", "interrupted"} {
		store, conversationID := streamFixture(t, state, true, []string{"答完了"})
		if streams := ConversationStreams(store, conversationID); len(streams) != 0 {
			t.Fatalf("a %s turn still answers %d stream(s): %+v", state, len(streams), streams)
		}
	}
}

// Clearing is what removes the row, and every terminal path the daemon has must call
// it. This states the contract the maintenance pass relied on: a cleared row is
// gone, whatever the operation state says.
func TestAClearedStreamIsGoneEvenIfTheOperationSaysOtherwise(t *testing.T) {
	store, conversationID := streamFixture(t, "not_sent", false, []string{"答一半"})
	streams := ConversationStreams(store, conversationID)
	if len(streams) != 1 {
		t.Fatalf("the fixture published one stream, got %+v", streams)
	}
	ClearConversationStream(store, streams[0].OperationId)
	if after := ConversationStreams(store, conversationID); len(after) != 0 {
		t.Fatalf("a cleared stream is still answered: %+v", after)
	}
}

// A conversation with no stream at all must answer nothing: the ordinary read path
// every settled conversation takes.
func TestAConversationWithoutStreamsAnswersNothing(t *testing.T) {
	store, conversationID := streamFixture(t, "not_sent", false, nil)
	if streams := ConversationStreams(store, conversationID); len(streams) != 0 {
		t.Fatalf("a quiet conversation answered %d stream(s): %+v", len(streams), streams)
	}
}

// Two turns of one conversation must not run their deltas together: each stream
// carries the operation that published it.
func TestStreamsFromTwoTurnsStayApart(t *testing.T) {
	store, conversationID := streamFixture(t, "not_sent", false, []string{"甲"})
	second := newUUID()
	kernelExec(store.Db, `INSERT INTO operations(id,task_id,node_id,instance_id,generation,spec,state,reserved,worker_active,dispatched_at)
      VALUES(?,?,?,?,?,?,?,?,?,?)`, second, "task-1", "node", "inst", 1, "{}", "not_sent", 0, 0, NowMillis())
	PublishConversationDelta(store, PiAdapterConversationDelta{
		TaskId: "task-1", ConversationId: conversationID, OperationId: second,
		EntryId: "entry-1", PartId: "0", Ordinal: 0, Delta: "乙", Text: "乙", Length: 1,
	})
	streams := ConversationStreams(store, conversationID)
	if len(streams) != 2 {
		t.Fatalf("two running turns answered %d stream(s), want 2: %+v", len(streams), streams)
	}
	if streams[0].OperationId == streams[1].OperationId {
		t.Fatalf("both streams claim operation %q", streams[0].OperationId)
	}
}

// A turn that ends for any reason leaves no stream behind. The production database
// held nine abandoned turns whose deltas outlived them, because the paths that end a
// turn are not all the settle path.
func TestATerminalTurnLeavesNoStreamBehind(t *testing.T) {
	for _, end := range []struct {
		name string
		run  func(*TaskStore, string)
	}{
		{name: "succeeded", run: func(store *TaskStore, operationID string) {
			store.MarkOperationSucceeded(operationID, "{}", nil, NowMillis())
		}},
		{name: "abandoned", run: func(store *TaskStore, operationID string) {
			kernelExec(store.Db, "UPDATE operations SET state='unknown' WHERE id=?", operationID)
			if !store.AbandonOperation(operationID, NowMillis()) {
				t.Fatalf("abandon was refused")
			}
		}},
	} {
		store, conversationID := streamFixture(t, "unknown", false, []string{"答一半"})
		streams := ConversationStreams(store, conversationID)
		if len(streams) != 1 {
			t.Fatalf("%s: the fixture published one stream, got %+v", end.name, streams)
		}
		end.run(store, streams[0].OperationId)
		if after := ConversationStreams(store, conversationID); len(after) != 0 {
			t.Fatalf("%s left %d stream(s) behind: %+v", end.name, len(after), after)
		}
		// The row itself must be gone, not only filtered out: a row that stays is a
		// row the next reader of this conversation has to reason about, and the
		// database held nine of them.
		if rows := kernelInt(kernelRow(store.Db, "SELECT COUNT(*) AS n FROM conversation_streams WHERE conversation_id=?", conversationID)["n"]); rows != 0 {
			t.Fatalf("%s left %d stream row(s) in the table", end.name, rows)
		}
	}
}
