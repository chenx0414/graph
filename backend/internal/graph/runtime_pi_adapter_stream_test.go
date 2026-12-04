package graph

import (
	"path/filepath"
	"testing"
	"time"
)

// liveFixture builds the live turn the adapter builds for a chat operation: a task
// with a conversation, an operation under it, and the turn that handles provider
// events. It drives the adapter itself, not PublishConversationDelta: a test that
// hand-writes the deltas proves the read path and nothing about whether a real turn
// ever writes them.
func liveFixture(t *testing.T) (*piAdapterLiveTurn, *TaskStore, string) {
	t.Helper()
	store := openTaskStore(t, filepath.Join(t.TempDir(), "graph.sqlite"))
	t.Cleanup(store.Close)
	store.RegisterProject("p1", "/tmp/p1", "[]")
	conversationID := newUUID()
	store.CreateConversationTask("task-1", "p1", "r", "chatting", 1, conversationID)
	workspace := "p1"
	store.CreateConversation(conversationID, nil, workspace, "task-1", "c", 1, NowMillis())
	store.CreateNode("task-1", "master", `{"role":"master","action":"supervise"}`, "inst")
	model := "seed"
	store.CreateInstance("inst", "task-1", "master", nil, &model, 0, 1)
	operationID := newUUID()
	instanceID := "inst"
	store.RecordOperationIntent(operationID, "task-1", "master", &instanceID, 1, "{}", 0, "")

	conversation := ConversationForTask(store, "task-1")
	if conversation == nil {
		t.Fatal("the fixture task has no conversation, so the turn would run without one")
	}
	operation := Operation{Id: operationID, TaskId: "task-1", NodeId: "master", ActivationId: ""}
	live := newPiAdapterLiveTurn(store, operation, instanceID, nil, conversation)
	return live, store, conversationID
}

func streamRows(store *TaskStore, conversationID string) int {
	return int(kernelInt(kernelRow(store.Db,
		"SELECT COUNT(*) AS n FROM conversation_streams WHERE conversation_id=?", conversationID)["n"]))
}

// A reply that arrives in pieces must reach the store while it arrives. This drives
// the adapter's own event path: message_start, a text_delta per piece, message_end.
func TestAPiecesReplyReachesTheStoreWhileItArrives(t *testing.T) {
	live, store, conversationID := liveFixture(t)

	live.handle(map[string]any{"type": "message_start"})
	pieces := []string{"第一段。", "第二段。", "第三段。"}
	seen := []int{}
	for _, piece := range pieces {
		live.handle(map[string]any{
			"type": "message_update",
			"assistantMessageEvent": map[string]any{
				"type": "text_delta", "contentIndex": float64(0), "delta": piece,
			},
		})
		seen = append(seen, streamRows(store, conversationID))
		// A provider that streams sends pieces closer together than the throttle, so
		// this holds the last pieces back exactly as a real turn does.
		time.Sleep(CONVERSATION_DELTA_FLUSH_MS / 4 * time.Millisecond)
	}
	if seen[len(seen)-1] == 0 {
		t.Fatalf("a reply arriving in %d pieces wrote no stream rows: per piece %v", len(pieces), seen)
	}
	live.handle(map[string]any{
		"type":    "message_end",
		"message": map[string]any{"role": "assistant", "content": joinDeltas(pieces)},
	})
	// Every piece has to be there once the turn ends: the throttle may hold one
	// back, but the end of the message is where it is owed to the reader.
	text := ""
	for _, stream := range ConversationStreams(store, conversationID) {
		text += stream.Text
	}
	if text != joinDeltas(pieces) {
		t.Fatalf("the turn ended carrying %q, want all %d pieces %q", text, len(pieces), joinDeltas(pieces))
	}
}

// The last piece must not be lost: a turn that ends has to flush what it buffered,
// whatever the throttle said.
func TestTheLastPieceIsFlushedWhenTheMessageEnds(t *testing.T) {
	live, store, conversationID := liveFixture(t)

	live.handle(map[string]any{"type": "message_start"})
	live.handle(map[string]any{
		"type": "message_update",
		"assistantMessageEvent": map[string]any{
			"type": "text_delta", "contentIndex": float64(0), "delta": "最后一段。",
		},
	})
	live.handle(map[string]any{
		"type":    "message_end",
		"message": map[string]any{"role": "assistant", "content": "最后一段。"},
	})

	text := ""
	for _, stream := range ConversationStreams(store, conversationID) {
		text += stream.Text
	}
	if text == "" {
		t.Fatal("the turn ended and wrote nothing: the reader would only ever see the finished message")
	}
}
