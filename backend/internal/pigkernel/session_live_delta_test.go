package pigkernel

import (
	"strings"
	"testing"
	"time"

	"github.com/MichaelKinsy/PiG/ai"
	"github.com/MichaelKinsy/PiG/durable/harness"
)

func generationState(text string) *harness.LiveState {
	return &harness.LiveState{
		Run: &harness.LiveRun{Turns: 1},
		Generation: &harness.LiveGeneration{Message: &ai.AssistantMessage{
			Content: []ai.AssistantContentBlock{ai.TextContent{Text: text}},
		}},
	}
}

// A reply that the kernel commits in growing partials has to reach the reader piece
// by piece. The live shape carries the text the committed partial holds, so the walk
// can report what grew since the last poll instead of waiting for the entry.
func TestLiveShapeCarriesTheCommittedPartialText(t *testing.T) {
	shape := liveShapeOf(generationState("第一段。"))
	if shape.text != "第一段。" {
		t.Fatalf("the live shape dropped the partial text, got %q", shape.text)
	}
}

// Each poll reports only what arrived since the previous one, so the deltas the
// reader receives concatenate to the reply and never repeat a character.
func TestDiffLiveReportsOnlyTheTextThatGrew(t *testing.T) {
	first := liveShapeOf(generationState("第一段。"))
	second := liveShapeOf(generationState("第一段。第二段。"))

	reports := diffLive(liveShape{}, first)
	if deltas := messageUpdates(reports); len(deltas) != 1 || deltas[0] != "第一段。" {
		t.Fatalf("the first partial reported %v, want one message_update carrying it whole", deltas)
	}

	reports = diffLive(first, second)
	if deltas := messageUpdates(reports); len(deltas) != 1 || deltas[0] != "第二段。" {
		t.Fatalf("the growth reported %v, want only the new piece", deltas)
	}

	if reports := diffLive(second, second); len(reports) != 0 {
		t.Fatalf("an unchanged partial reported %v", reports)
	}
}

// A partial that is not an extension of the previous one is not a delta: the reader
// must not be handed characters that contradict what it already shows, so nothing is
// reported and the finished message corrects the transcript.
func TestDiffLiveReportsNoDeltaWhenTheTextIsNotAnExtension(t *testing.T) {
	previous := liveShapeOf(generationState("旧的一段。"))
	next := liveShapeOf(generationState("完全不同的回答。"))
	if reports := diffLive(previous, next); len(reports) != 0 {
		t.Fatalf("a rewritten partial reported %v, want nothing", reports)
	}
}

// The pieces the reader receives concatenate to the committed partial: no character
// is dropped between two polls and none is sent twice.
func TestTheReportedPiecesConcatenateToTheReply(t *testing.T) {
	partials := []string{"甲", "甲乙", "甲乙丙", "甲乙丙丁"}
	previous := liveShapeOf(generationState(""))
	joined := strings.Builder{}
	for _, partial := range partials {
		next := liveShapeOf(generationState(partial))
		for _, report := range diffLive(previous, next) {
			joined.WriteString(textDeltaOf(report))
		}
		previous = next
	}
	if joined.String() != "甲乙丙丁" {
		t.Fatalf("the reader received %q, want the whole reply once", joined.String())
	}
}

func textDeltaOf(report map[string]any) string {
	update, _ := report["assistantMessageEvent"].(map[string]any)
	delta, _ := update["delta"].(string)
	return delta
}

// messageUpdates keeps only the reports that carry text, so a test about the delta
// contract does not restate the run and tool reports beside it.
func messageUpdates(reports []map[string]any) []string {
	deltas := []string{}
	for _, report := range reports {
		if report["type"] == "message_update" {
			deltas = append(deltas, textDeltaOf(report))
		}
	}
	return deltas
}

// The walk samples at the interval the kernel commits partials at, so a piece never
// waits for a second sample to be reported.
func TestTheWalkSamplesAsOftenAsTheKernelCommits(t *testing.T) {
	if livePollInterval > harnessPartialInterval {
		t.Fatalf("the walk samples every %v, which is slower than the kernel commits a partial (%v)", livePollInterval, harnessPartialInterval)
	}
}

// harnessPartialInterval is the kernel's own default for committing a partial: the
// value Settings.Progress.PartialIntervalMs holds when a session sets no override.
const harnessPartialInterval = 100 * time.Millisecond

// A message_update has to carry the message it updates: the readers of the event take
// the reply text from message.content, so an event with only the delta reaches them and
// writes nothing.
func TestAMessageUpdateCarriesTheTextItReports(t *testing.T) {
	previous := liveShapeOf(generationState(""))
	next := liveShapeOf(generationState("第一段。"))
	reports := diffLive(previous, next)
	if len(reports) == 0 || reports[0]["type"] != "message_update" {
		t.Fatalf("the growth reported %v", reports)
	}
	message, _ := reports[0]["message"].(map[string]any)
	if message == nil {
		t.Fatal("the message_update carries no message, so a reader has no text to store")
	}
	if got := kernelText(message["content"]); got != "第一段。" {
		t.Fatalf("the message_update carries %q, want the text it reports %q", got, "第一段。")
	}
}
