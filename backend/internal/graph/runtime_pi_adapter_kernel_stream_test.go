package graph

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chenx0414/graph/backend/internal/pigkernel"
)

// A reply the kernel commits as growing partials has to reach the reader while it
// arrives, and the reader must end with every piece. This drives a real kernel session
// with a provider that streams pieces, and the turn the adapter builds for a chat
// operation, so the assertion is about the path a real turn takes. Nothing here writes
// a delta itself.
func TestAKernelPartialReachesTheStoreWhileTheReplyArrives(t *testing.T) {
	live, store, conversationID := liveFixture(t)
	pieces := []string{"第一段。", "第二段。", "第三段。"}

	// The provider holds each piece until the reader has shown the one before it, so
	// the store is read while the reply is still open instead of after it settles.
	shown := make(chan string, len(pieces))
	session, err := pigkernel.OpenSession(context.Background(), pigkernel.SessionOptions{
		Database: filepath.Join(t.TempDir(), "kernel.sqlite"),
		Identity: "agent-live-" + conversationID,
		Model:    pigkernel.ModelSpec{ProviderID: "seed", Id: "seed", API: "seed", Name: "seed"},
		Provider: pigkernel.ProviderBridge{Stream: stagedBridge(pieces, shown)},
		OnEvent:  func(event map[string]any) { live.handle(event) },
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

	// Every piece but the last has to be readable before the next one arrives: that is
	// what "visible while it arrives" means, and the last piece is checked at the end.
	seen := ""
	for _, piece := range pieces[:len(pieces)-1] {
		text := waitForStreamText(t, store, conversationID, seen, piece)
		if !strings.HasSuffix(text, piece) {
			t.Fatalf("the reader saw %q, want the piece that just arrived %q", text, piece)
		}
		seen = text
		shown <- piece
	}
	if err := <-done; err != nil {
		t.Fatalf("run the turn: %v", err)
	}

	text := ""
	for _, stream := range ConversationStreams(store, conversationID) {
		text += stream.Text
	}
	if text != joinDeltas(pieces) {
		t.Fatalf("the reader ended with %q, want every piece the kernel committed %q", text, joinDeltas(pieces))
	}
}

// waitForStreamText polls the store until the piece is readable past what was seen,
// and fails when it never becomes readable: the value is the product's, not a duration.
func waitForStreamText(t *testing.T, store *TaskStore, conversationID, seen, want string) string {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		text := ""
		for _, stream := range ConversationStreams(store, conversationID) {
			text += stream.Text
		}
		if len(text) > len(seen) && strings.HasSuffix(text, want) {
			return text
		}
		if time.Now().After(deadline) {
			t.Fatalf("the reader never saw %q, it last showed %q", want, text)
		}
		<-tick.C
	}
}

// stagedBridge answers a prompt with the pieces of a reply, one text_delta each, and
// waits for the reader to show a piece before sending the next one.
func stagedBridge(pieces []string, shown chan string) pigkernel.StreamFunc {
	return func(ctx context.Context, transcript []map[string]any, options map[string]any) (pigkernel.EventStream, error) {
		return &stagedPieces{pieces: pieces, shown: shown}, nil
	}
}

type stagedPieces struct {
	pieces []string
	shown  chan string
	index  int
	text   string
}

func (stream *stagedPieces) Next() (map[string]any, bool) {
	if stream.index >= len(stream.pieces) {
		return nil, false
	}
	if stream.index > 0 {
		<-stream.shown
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

func (stream *stagedPieces) Result() map[string]any {
	return map[string]any{
		"role": "assistant", "content": []any{map[string]any{"type": "text", "text": stream.text}},
		"stopReason": "stop",
	}
}
