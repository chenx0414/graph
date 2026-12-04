package pigkernel

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MichaelKinsy/PiG/ai"
	"github.com/MichaelKinsy/PiG/durable"
	"github.com/MichaelKinsy/PiG/durable/harness"
)

// graph: matches Settings.Progress.PartialIntervalMs, so no committed piece waits for a second sample; one poll costs about 0.2 ms.
const livePollInterval = 100 * time.Millisecond

type liveShape struct {
	busy        bool
	turns       int
	text        string
	tools       map[string]string
	names       map[string]string
	args        map[string]ai.JsonObject
	outputs     map[string]string
	compactions map[string]string
	lastEntry   durable.EntryId
}

func liveShapeOf(state *harness.LiveState) liveShape {
	shape := liveShape{tools: map[string]string{}, names: map[string]string{}, args: map[string]ai.JsonObject{}, outputs: map[string]string{}, compactions: map[string]string{}}
	if state == nil {
		return shape
	}
	if state.Run != nil {
		shape.busy = true
		shape.turns = state.Run.Turns
	}
	if state.Generation != nil && state.Generation.Message != nil {
		liveDiag("gen content blocks=%d", len(state.Generation.Message.Content))
		for _, block := range state.Generation.Message.Content {
			liveDiag("gen block type=%T", block)
			switch block := block.(type) {
			case ai.TextContent:
				shape.text += block.Text
			case ai.ToolCall:
				shape.names[block.ID] = block.Name
				shape.args[block.ID] = block.Arguments
			}
		}
	}
	for _, slot := range state.Tools {
		shape.tools[slot.CallId] = string(slot.Status)
		if slot.Name != "" {
			shape.names[slot.CallId] = slot.Name
		}
		if slot.Output != nil {
			shape.outputs[slot.CallId] = *slot.Output
		}
	}
	for _, compaction := range state.Compactions {
		shape.compactions[strconv.FormatInt(int64(compaction.TaskId), 10)] = string(compaction.Trigger)
	}
	return shape
}

func diffLive(previous, next liveShape) []map[string]any {
	reports := []map[string]any{}
	if delta, ok := grownText(previous.text, next.text); ok {
		reports = append(reports, map[string]any{
			"type": "message_update",
			"message": map[string]any{
				"role":    "assistant",
				"content": []any{map[string]any{"type": "text", "text": next.text}},
			},
			"assistantMessageEvent": map[string]any{
				"type": "text_delta", "contentIndex": float64(0), "delta": delta,
			},
		})
	}
	if !previous.busy && next.busy {
		reports = append(reports, map[string]any{"type": "agent_start"})
	}
	if next.turns > previous.turns {
		reports = append(reports, map[string]any{"type": "turn_start"})
	}
	for callId, status := range next.tools {
		before, known := previous.tools[callId]
		if known && before == status {
			continue
		}
		switch status {
		case string(harness.ToolSlotPending), string(harness.ToolSlotRunning):
			if !known {
				report := map[string]any{"type": "tool_execution_start", "toolCallId": callId}
				if name := liveToolName(previous, next, callId); name != "" {
					report["toolName"] = name
				}
				if args, ok := next.args[callId]; ok && args != nil {
					report["args"] = args
				}
				reports = append(reports, report)
			}
		case string(harness.ToolSlotDone):
			result := map[string]any{"content": []any{}}
			if output := next.outputs[callId]; output != "" {
				result["content"] = []any{map[string]any{"type": "text", "text": output}}
			}
			report := map[string]any{"type": "tool_execution_end", "toolCallId": callId, "isError": false, "result": result}
			if name := liveToolName(previous, next, callId); name != "" {
				report["toolName"] = name
			}
			reports = append(reports, report)
		}
	}
	if previous.busy && !next.busy {
		reports = append(reports, map[string]any{"type": "agent_end"})
	}
	return reports
}

func liveToolName(previous, next liveShape, callId string) string {
	if name := next.names[callId]; name != "" {
		return name
	}
	return previous.names[callId]
}

func startedCompactions(previous, next liveShape) []string {
	reasons := []string{}
	for key, reason := range next.compactions {
		if _, known := previous.compactions[key]; !known {
			reasons = append(reasons, reason)
		}
	}
	return reasons
}

func finishedCompactions(previous, next liveShape) []string {
	reasons := []string{}
	for key, reason := range previous.compactions {
		if _, kept := next.compactions[key]; !kept {
			reasons = append(reasons, reason)
		}
	}
	return reasons
}

func (session *Session) watchLive(ctx context.Context) func() {
	liveDiag("watchLive OnEvent_nil=%v conversation_nil=%v", session.OnEvent == nil, session.conversation == nil)
	if session.OnEvent == nil {
		return func() {}
	}
	walk := &liveWalk{session: session}
	walk.seed(ctx)
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			case <-ctx.Done():
				return
			case <-time.After(livePollInterval):
			}
			walk.poll(ctx)
		}
	}()
	return func() {
		close(stop)
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
		walk.poll(context.WithoutCancel(ctx))
	}
}

type liveWalk struct {
	session *Session
	mutex   sync.Mutex
	seeded  bool
	seen    liveShape
}

// graph: a rewritten partial is not a delta, so its characters must not reach the reader; the finished message corrects it.
func grownText(previous, next string) (string, bool) {
	if !strings.HasPrefix(next, previous) || len(next) == len(previous) {
		return "", false
	}
	return next[len(previous):], true
}

func (walk *liveWalk) seed(ctx context.Context) bool {
	walk.mutex.Lock()
	defer walk.mutex.Unlock()
	session := walk.session
	if session.conversation == nil {
		liveDiag("seed refused: conversation_nil")
		return false
	}
	page, err := session.conversation.Entries(ctx, durable.EntryQuery{}, 1, nil)
	if err != nil {
		liveDiag("seed refused: entries err=%v", err)
		return false
	}
	if len(page.Items) > 0 {
		walk.seen.lastEntry = page.Items[0].Id
	}
	walk.seeded = true
	liveDiag("seed ok lastEntry=%d", walk.seen.lastEntry)
	return true
}

func (walk *liveWalk) poll(ctx context.Context) {
	walk.mutex.Lock()
	seeded := walk.seeded
	walk.mutex.Unlock()
	if !seeded && !walk.seed(ctx) {
		return
	}
	walk.mutex.Lock()
	defer walk.mutex.Unlock()
	session := walk.session
	if session.conversation == nil {
		return
	}
	previous := walk.seen
	next := previous
	if session.kernel == nil {
		liveDiag("poll: kernel_nil")
	} else {
		state, err := durable.Snapshot(ctx, session.kernel.Harness(), harness.LiveDoc, session.conversation.Id())
		if err != nil {
			liveDiag("poll: snapshot err=%v", err)
		} else if state == nil {
			liveDiag("poll: snapshot nil")
		} else {
			next = liveShapeOf(state)
			liveDiag("poll: text=%d->%d busy=%v gen=%v", len(previous.text), len(next.text), next.busy, state.Generation != nil)
		}
	}
	for _, report := range diffLive(previous, next) {
		session.OnEvent(report)
	}
	for _, reason := range startedCompactions(previous, next) {
		session.OnEvent(map[string]any{"type": "compaction_start", "reason": reason})
	}
	for _, reason := range finishedCompactions(previous, next) {
		session.reportCompactionEnd(reason, "")
	}
	session.publishEntries(ctx, &previous)
	next.lastEntry = previous.lastEntry
	walk.seen = next
}

func messageMap(message ai.Message) map[string]any {
	body, err := json.Marshal(message)
	if err != nil {
		return map[string]any{}
	}
	decoded := map[string]any{}
	if err := json.Unmarshal(body, &decoded); err != nil {
		return map[string]any{}
	}
	return decoded
}

func entryToolReports(messages []ai.Message) []map[string]any {
	reports := []map[string]any{}
	for _, message := range messages {
		switch typed := message.(type) {
		case ai.AssistantMessage:
			for _, block := range typed.Content {
				call, ok := block.(ai.ToolCall)
				if !ok || call.ID == "" {
					continue
				}
				report := map[string]any{"type": "tool_execution_start", "toolCallId": call.ID}
				if call.Name != "" {
					report["toolName"] = call.Name
				}
				if call.Arguments != nil {
					report["args"] = map[string]any(call.Arguments)
				}
				reports = append(reports, report)
			}
		case ai.ToolResultMessage:
			if typed.ToolCallID == "" {
				continue
			}
			content := []any{}
			for _, part := range typed.Content {
				if text, ok := part.(ai.TextContent); ok && text.Text != "" {
					content = append(content, map[string]any{"type": "text", "text": text.Text})
				}
			}
			report := map[string]any{
				"type": "tool_execution_end", "toolCallId": typed.ToolCallID, "isError": typed.IsError,
				"result": map[string]any{"content": content},
			}
			if typed.ToolName != "" {
				report["toolName"] = typed.ToolName
			}
			reports = append(reports, report)
		}
	}
	return reports
}

func (session *Session) publishEntries(ctx context.Context, seen *liveShape) {
	if session.conversation == nil {
		return
	}
	page, err := session.conversation.Entries(ctx, durable.EntryQuery{ConversationId: session.conversation.Id()}, 50, nil)
	if err != nil {
		return
	}
	fresh := []durable.EntryRecord{}
	for index := len(page.Items) - 1; index >= 0; index-- {
		entry := page.Items[index]
		if entry.Id <= seen.lastEntry {
			continue
		}
		fresh = append(fresh, entry)
	}
	if len(fresh) > 0 {
		seen.lastEntry = fresh[len(fresh)-1].Id
	}
	for _, entry := range fresh {
		for _, message := range entry.Model {
			if _, ok := message.(ai.AssistantMessage); ok {
				session.OnEvent(map[string]any{"type": "message_end", "message": messageMap(message)})
			}
			for _, report := range entryToolReports([]ai.Message{message}) {
				session.OnEvent(report)
			}
		}
	}

}

// graph: temporary diagnostic - remove once the chat stream is confirmed on a real instance.
const liveDiagBuild = "c919178d+diag1"

var liveDiagCount atomic.Int64

// graph: temporary diagnostic - remove once the chat stream is confirmed on a real instance.
func liveDiag(format string, args ...any) {
	n := liveDiagCount.Add(1)
	if n > 400 {
		return
	}
	fmt.Printf("[live-diag %s #%d] %s\n", liveDiagBuild, n, fmt.Sprintf(format, args...))
}
