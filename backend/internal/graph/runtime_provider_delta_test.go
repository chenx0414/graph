package graph

import (
	"context"
	"path/filepath"
	"testing"
)

// The provider bridge is where a reply's text leaves the model, so a delta is reported
// from there: waiting for the kernel's live walk made the store grow only when that walk
// sampled a committed partial, which a turn never observed on a real instance.
func TestTheProviderBridgeReportsEachDeltaAsItArrives(t *testing.T) {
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

	pieces := []string{"第一段。", "第二段。", "第三段。"}
	stream := &stubModelStream{events: textDeltaEvents(pieces)}
	var reported []map[string]any
	bridge := pigProviderBridge(func(any, map[string]any, map[string]any) (ModelEventStream, error) {
		return stream, nil
	}, nil, nil, func(event map[string]any) {
		reported = append(reported, event)
	})

	// The events the bridge hands the kernel are the same ones it reports: no timer, no
	// sampling, one report per delta.
	source, err := bridge.Stream(context.Background(), nil, nil)
	if err != nil {
		t.Fatalf("open the provider stream: %v", err)
	}
	text := ""
	for index := 0; ; index++ {
		event, ok := source.Next()
		if !ok {
			break
		}
		if delta, ok := providerTextDelta(event); ok {
			text += delta
			writer.HandleEvent(reported[index])
			// The first piece is owed to the reader at once: no timer, no sampling.
			if index == 0 {
				if shown := streamText(store, conversationID); shown != delta {
					t.Fatalf("the first piece shows %q, want %q", shown, delta)
				}
			}
		}
	}
	writer.Finish(text)
	if shown := streamText(store, conversationID); shown != joinDeltas(pieces) {
		t.Fatalf("the store ended with %q, want every piece %q", shown, joinDeltas(pieces))
	}
}

// A delta reported by the bridge carries the whole message it belongs to, because the
// readers of a message_update take the text from message.content.
func TestAProviderDeltaReportCarriesItsMessage(t *testing.T) {
	events := textDeltaEvents([]string{"甲。"})
	report := providerTextReport(events[0], "甲。")
	if report["type"] != "message_update" {
		t.Fatalf("the report is %v", report)
	}
	message, _ := report["message"].(map[string]any)
	if message == nil {
		t.Fatal("the report carries no message")
	}
	if got := kernelGraphLaneMessageText(message["content"]); got != "甲。" {
		t.Fatalf("the report carries %q, want %q", got, "甲。")
	}
}

// stubModelStream is a provider response that yields the events it was built with.
type stubModelStream struct {
	events []map[string]any
	index  int
	text   string
}

func (stream *stubModelStream) Next() (map[string]any, bool) {
	if stream.index >= len(stream.events) {
		return nil, false
	}
	event := stream.events[stream.index]
	stream.index++
	if delta, ok := providerTextDelta(event); ok {
		stream.text += delta
	}
	return event, true
}

func (stream *stubModelStream) Result() map[string]any {
	return map[string]any{
		"role": "assistant", "content": []any{map[string]any{"type": "text", "text": stream.text}},
		"stopReason": "stop",
	}
}

// textDeltaEvents is a provider's text_delta events, each carrying the partial the bridge
// reads the message from.
func textDeltaEvents(pieces []string) []map[string]any {
	events := []map[string]any{}
	text := ""
	for _, piece := range pieces {
		text += piece
		events = append(events, map[string]any{
			"type": "text_delta", "contentIndex": 0, "delta": piece,
			"partial": map[string]any{
				"role": "assistant", "content": []any{map[string]any{"type": "text", "text": text}},
			},
		})
	}
	return events
}
