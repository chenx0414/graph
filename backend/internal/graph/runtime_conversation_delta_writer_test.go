package graph

import (
	"path/filepath"
	"testing"
)

// The chat and project conversations reach the store through the graph lane host, not
// through the turn the master runs, so the writer is proved on this path: a text_delta
// that arrives has to be readable while the reply is still open.
func TestAChatDeltaReachesTheStoreWhileTheReplyArrives(t *testing.T) {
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
		t.Fatal("the fixture task has no conversation, so the writer has nowhere to publish")
	}
	writer := newConversationDeltaWriter(store, "task-1", "master", operationID, conversation)
	if writer == nil {
		t.Fatal("the writer refused a task that has a conversation")
	}

	pieces := []string{"第一段。", "第二段。", "第三段。"}
	text := ""
	for _, piece := range pieces {
		text += piece
		writer.TextDelta(text, piece)
	}
	writer.Finish(text)

	streams := ConversationStreams(store, conversationID)
	if len(streams) != 1 {
		t.Fatalf("the reply reached the store as %d stream rows, want the one part it wrote", len(streams))
	}
	if streams[0].Text != text {
		t.Fatalf("the store shows %q, want every piece %q", streams[0].Text, text)
	}
}

// A piece that arrives after the throttle window is written when it arrives, so a
// reader polling the store sees the reply grow instead of only appearing at the end.
func TestAChatDeltaIsReadableBeforeTheReplyEnds(t *testing.T) {
	store := openTaskStore(t, filepath.Join(t.TempDir(), "graph.sqlite"))
	t.Cleanup(store.Close)
	store.RegisterProject("p1", "/tmp/p1", "[]")
	conversationID := newUUID()
	store.CreateConversationTask("task-1", "p1", "r", "chatting", 1, conversationID)
	store.CreateConversation(conversationID, nil, "p1", "task-1", "c", 1, NowMillis())
	store.CreateNode("task-1", "master", `{"role":"master","action":"supervise"}`, "inst")
	model := "seed"
	store.CreateInstance("inst", "task-1", "master", nil, &model, 0, 1)
	operationID := newUUID()
	instanceID := "inst"
	store.RecordOperationIntent(operationID, "task-1", "master", &instanceID, 1, "{}", 0, "")
	writer := newConversationDeltaWriter(store, "task-1", "master", operationID, ConversationForTask(store, "task-1"))
	if writer == nil {
		t.Fatal("the fixture task has no conversation")
	}

	writer.TextDelta("第一段。", "第一段。")
	if shown := streamText(store, conversationID); shown != "第一段。" {
		t.Fatalf("the store shows %q while the reply is open, want the piece that just arrived", shown)
	}
}

func streamText(store *TaskStore, conversationID string) string {
	text := ""
	for _, stream := range ConversationStreams(store, conversationID) {
		text += stream.Text
	}
	return text
}

// The writer is what both OnEvent paths call, so a task whose conversation cannot be
// resolved must be told apart from one that has none: skipping in silence is what let
// the chat path look healthy while it wrote nothing.
func TestTheWriterRefusesATaskWithoutAConversation(t *testing.T) {
	store := openTaskStore(t, filepath.Join(t.TempDir(), "graph.sqlite"))
	t.Cleanup(store.Close)
	store.RegisterProject("p1", "/tmp/p1", "[]")
	store.CreateConversationTask("task-2", "p1", "r", "chatting", 1, "")
	if writer := newConversationDeltaWriter(store, "task-2", "master", newUUID(), ConversationForTask(store, "task-2")); writer != nil {
		t.Fatal("a task with no conversation must not get a writer")
	}
	if writer := newConversationDeltaWriter(store, "task-missing", "master", newUUID(), nil); writer != nil {
		t.Fatal("an unknown task must not get a writer")
	}
}

// The graph lane host hands the writer the provider event as it arrived, so the shape
// that carries a delta is parsed here, once, for every chat and project turn.
func TestTheWriterReadsTheEventShapeTheLaneHostHandsIt(t *testing.T) {
	store := openTaskStore(t, filepath.Join(t.TempDir(), "graph.sqlite"))
	t.Cleanup(store.Close)
	store.RegisterProject("p1", "/tmp/p1", "[]")
	conversationID := newUUID()
	store.CreateConversationTask("task-1", "p1", "r", "chatting", 1, conversationID)
	store.CreateConversation(conversationID, nil, "p1", "task-1", "c", 1, NowMillis())
	store.CreateNode("task-1", "master", `{"role":"master","action":"supervise"}`, "inst")
	model := "seed"
	store.CreateInstance("inst", "task-1", "master", nil, &model, 0, 1)
	operationID := newUUID()
	instanceID := "inst"
	store.RecordOperationIntent(operationID, "task-1", "master", &instanceID, 1, "{}", 0, "")
	writer := newConversationDeltaWriter(store, "task-1", "master", operationID, ConversationForTask(store, "task-1"))
	if writer == nil {
		t.Fatal("the fixture task has no conversation")
	}

	text := ""
	for _, piece := range []string{"甲。", "乙。", "丙。"} {
		text += piece
		writer.HandleEvent(map[string]any{
			"type":                  "message_update",
			"message":               map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "text", "text": text}}},
			"assistantMessageEvent": map[string]any{"type": "text_delta", "contentIndex": float64(0), "delta": piece},
		})
	}
	writer.Finish(text)

	if shown := streamText(store, conversationID); shown != text {
		t.Fatalf("the store shows %q, want every piece the provider sent %q", shown, text)
	}
	// A thinking delta is not reply text and must not reach the transcript.
	writer.HandleEvent(map[string]any{
		"type":                  "message_update",
		"message":               map[string]any{"role": "assistant", "content": "思考"},
		"assistantMessageEvent": map[string]any{"type": "thinking_delta", "contentIndex": float64(1), "delta": "思考"},
	})
	if shown := streamText(store, conversationID); shown != text {
		t.Fatalf("a thinking delta changed the transcript to %q", shown)
	}
}
