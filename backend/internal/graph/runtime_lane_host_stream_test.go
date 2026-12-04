package graph

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/chenx0414/graph/backend/internal/pigkernel"
)

// The chat and project conversations produce their reply through the graph lane host,
// whose OnEvent is what carries a delta to the store. This drives that OnEvent with the
// events a kernel session emits while a reply streams, and asks whether the store grows
// before the turn ends.
func TestTheLaneHostOnEventWritesWhileTheReplyStreams(t *testing.T) {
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

	// The writer the lane host builds for a node, wired to the store the same way.
	writer := newConversationDeltaWriter(store, "task-1", "master", operationID, ConversationForTask(store, "task-1"))
	if writer == nil {
		t.Fatal("the lane host could not build a writer for a task that has a conversation")
	}
	// The lane host's switch: a message_update carries a delta, a message_end owes the
	// rest. This is the same two calls the host makes, in the same shape.
	onEvent := func(event map[string]any) {
		switch kind, _ := event["type"].(string); kind {
		case "message_update":
			writer.HandleEvent(event)
		case "message_end":
			message, _ := event["message"].(map[string]any)
			writer.Finish(kernelGraphLaneMessageText(message["content"]))
		}
	}

	// A kernel session whose provider streams three pieces, each reported through the
	// same message_update shape the kernel commits a partial with.
	release := make(chan struct{})
	pieces := []string{"第一段。", "第二段。", "第三段。"}
	session, err := pigkernel.OpenSession(context.Background(), pigkernel.SessionOptions{
		Database: filepath.Join(t.TempDir(), "kernel.sqlite"),
		Identity: "agent-chat-" + conversationID,
		Model:    pigkernel.ModelSpec{ProviderID: "seed", Id: "seed", API: "seed", Name: "seed"},
		Provider: pigkernel.ProviderBridge{Stream: gatedBridge(pieces, release)},
		OnEvent:  onEvent,
	})
	if err != nil {
		t.Fatalf("open the kernel session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	done := make(chan error, 1)
	go func() {
		_, promptErr := session.Prompt(context.Background(), "讲三段话")
		done <- promptErr
	}()

	if shown := waitForStreamText(t, store, conversationID, "", pieces[0]); shown != pieces[0] {
		t.Fatalf("the store shows %q while the reply is open, want the first piece %q", shown, pieces[0])
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("run the turn: %v", err)
	}
	if shown := streamText(store, conversationID); shown != joinDeltas(pieces) {
		t.Fatalf("the store ended with %q, want every piece %q", shown, joinDeltas(pieces))
	}
}

// gatedBridge answers a prompt with pieces, holding every piece after the first until
// the reader has shown the one before it.
func gatedBridge(pieces []string, release chan struct{}) pigkernel.StreamFunc {
	return func(ctx context.Context, transcript []map[string]any, options map[string]any) (pigkernel.EventStream, error) {
		return &gatedPieces{pieces: pieces, release: release}, nil
	}
}

type gatedPieces struct {
	pieces  []string
	release chan struct{}
	index   int
	text    string
}

func (stream *gatedPieces) Next() (map[string]any, bool) {
	if stream.index >= len(stream.pieces) {
		return nil, false
	}
	if stream.index > 0 {
		select {
		case <-stream.release:
		case <-time.After(150 * time.Millisecond):
		}
	}
	piece := stream.pieces[stream.index]
	stream.index++
	stream.text += piece
	return map[string]any{
		"type": "text_delta", "contentIndex": 0, "delta": piece,
		"partial": map[string]any{
			"role": "assistant", "content": []any{map[string]any{"type": "text", "text": stream.text}},
		},
	}, true
}

func (stream *gatedPieces) Result() map[string]any {
	return map[string]any{
		"role": "assistant", "content": []any{map[string]any{"type": "text", "text": stream.text}},
		"stopReason": "stop",
	}
}
