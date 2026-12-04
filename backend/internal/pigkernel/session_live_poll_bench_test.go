package pigkernel

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/MichaelKinsy/PiG/durable/harness"
)

// A poll is one snapshot of the live document plus one page of entries, and the walk
// repeats it for as long as a turn runs. Its cost is what decides the poll interval,
// so it is measured instead of guessed.
func BenchmarkLiveWalkPoll(b *testing.B) {
	ctx := context.Background()
	database := filepath.Join(b.TempDir(), "tasks.sqlite")
	resident, err := openResident(ctx, database)
	if err != nil {
		b.Fatalf("open the kernel: %v", err)
	}
	conversation, err := conversationFor(ctx, resident.kernel, "agent-bench", harness.AgentChange{})
	if err != nil {
		b.Fatalf("open the conversation: %v", err)
	}
	walk := &liveWalk{session: &Session{
		kernel:       resident.kernel,
		conversation: conversation,
		OnEvent:      func(map[string]any) {},
	}}
	if !walk.seed(ctx) {
		b.Fatal("the walk did not seed")
	}
	b.ResetTimer()
	for range b.N {
		walk.poll(ctx)
	}
}
