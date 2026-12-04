package main

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"graph/app/gwui/kit"
	gwtheme "graph/app/gwui/theme"
)

// answerClockWindow bounds how old the start of a still streaming answer may be
// for the chat to trust it against the clock. A conversation restored from the
// console can carry a timestamp from another day, and a stopwatch counting from
// it would be a made up number rather than a measurement.
const answerClockWindow = 12 * time.Hour

// answerClockKey names the answer a stopwatch reading belongs to. A streaming
// answer reaches the chat as a live entry and comes back from the console under
// another message ID once it settles, so the operation is the name both share.
func answerClockKey(message transcriptMessage) string {
	if message.OperationID != "" {
		return "op:" + message.OperationID
	}
	if message.ID != "" {
		return "id:" + message.ID
	}
	return ""
}

// answerClock reports how long an answer has been running, and remembers the
// last reading of a streaming answer so the settled answer keeps it instead of
// waiting for the next poll. The second result is false when there is nothing
// measured to show: no timestamp, a timestamp from long ago, or a settled answer
// the window never saw running.
func (c *chatState) answerClock(message transcriptMessage, now time.Time) (time.Duration, bool) {
	if message.Role != "assistant" || message.CreatedAt <= 0 {
		return 0, false
	}
	key := answerClockKey(message)
	if key == "" {
		return 0, false
	}
	start := time.UnixMilli(message.CreatedAt)
	if c.answerClockRuns(message) {
		elapsed := now.Sub(start)
		if elapsed < 0 || elapsed > answerClockWindow {
			return 0, false
		}
		c.rememberAnswerClock(key, elapsed)
		return elapsed, true
	}
	if recorded, ok := c.answerClocks[key]; ok && recorded > 0 {
		return time.Duration(recorded) * time.Millisecond, true
	}
	if message.DurationMs > 0 {
		span := time.Duration(message.DurationMs) * time.Millisecond
		if span <= answerClockWindow {
			return span, true
		}
	}
	return 0, false
}

func (c *chatState) answerClockRuns(message transcriptMessage) bool {
	if messageStreaming(message) {
		return true
	}
	if message.Role != "assistant" || !c.roundPhase().busy() {
		return false
	}
	return answerClockKey(message) == c.currentAnswerKey()
}

func (c *chatState) currentAnswerKey() string {
	lastUser, lastAnswer := -1, -1
	for index, message := range c.messages {
		switch message.Role {
		case "user":
			lastUser = index
		case "assistant":
			lastAnswer = index
		}
	}
	if lastAnswer < 0 || lastAnswer < lastUser {
		return ""
	}
	return answerClockKey(c.messages[lastAnswer])
}

// rememberAnswerClock keeps the reading of a streaming answer for the frame that
// shows it settled.
func (c *chatState) rememberAnswerClock(key string, elapsed time.Duration) {
	if c.answerClocks == nil {
		c.answerClocks = map[string]int64{}
	}
	c.answerClocks[key] = elapsed.Milliseconds()
}

// answerClockRow draws the stopwatch above an answer that is still being written,
// or keeps its last reading above the answer that just landed. It asks for the
// next second while the answer runs, so the window keeps counting on its own.
func (c *chatState) answerClockRow(ctx *ui.Context, message transcriptMessage) {
	label, ok := c.answerClockLabel(ctx, message)
	if !ok {
		return
	}
	t := gwtheme.Of(ctx)
	kit.Text(ctx, label, t.Text.Xs).TextColor(t.Muted).SingleLine()
}

// answerClockLabel is the stopwatch reading, and whether there is one to show. It is
// separate from the row so the state word and the retry can share that one line
// instead of adding a line of their own.
func (c *chatState) answerClockLabel(ctx *ui.Context, message transcriptMessage) (string, bool) {
	elapsed, ok := c.answerClock(message, ctx.Now())
	if !ok {
		return "", false
	}
	label := "已用时 " + codexWorkedFor(elapsed)
	if c.answerClockRuns(message) {
		label = "正在回复 · 用时 " + codexWorkedFor(elapsed)
		ctx.After(time.Second)
	}
	return label, true
}

// answerStateLabel is the word the transcript puts over an answer whose state the
// stopwatch cannot express. A finished or running answer says nothing here: the
// stopwatch and its "正在回复" already carry those. An interrupted one has to say so,
// because otherwise it looks exactly like an answer that ended on purpose.
func (c *chatState) answerStateLabel(message transcriptMessage) string {
	if messageInterrupted(message) {
		return "已中断"
	}
	if messagePhaseOf(message) == messagePhaseFailed {
		return "已失败"
	}
	return ""
}

// retryTextFor is the text a retry would send: the user message that opened the
// round this answer belongs to. A reply with no user message before it has nothing
// to send again, and a reply that finished has nothing to recover.
func (c *chatState) retryTextFor(answer transcriptMessage) (string, bool) {
	if !messageInterrupted(answer) {
		return "", false
	}
	found := -1
	for index := range c.messages {
		if c.messages[index].ID == answer.ID {
			found = index
			break
		}
	}
	if found < 0 {
		return "", false
	}
	for index := found - 1; index >= 0; index-- {
		if c.messages[index].Role != "user" {
			continue
		}
		if text := strings.TrimSpace(c.messages[index].Text); text != "" {
			return text, true
		}
		return "", false
	}
	return "", false
}

// answerStateRow draws the state word and the retry beside the stopwatch reading, on
// the same line, so nothing below it moves when the state appears. It draws nothing
// for an answer whose state the stopwatch already carries.
func (c *chatState) answerStateRow(ctx *ui.Context, message transcriptMessage) {
	label := c.answerStateLabel(message)
	text, retryable := c.retryTextFor(message)
	clock, hasClock := c.answerClockLabel(ctx, message)
	if label == "" && !retryable && !hasClock {
		return
	}
	t := gwtheme.Of(ctx)
	th := ctx.Theme()
	// The height is the stopwatch line's, fixed: the retry button is taller than the
	// text beside it, so without this the answer below moves the moment a reply is
	// interrupted.
	row := ui.Row(ctx).FillWidth().Gap(th.Space(2)).AlignItems(ui.Center).
		Height(gwtheme.Of(ctx).Text.Xs * 1)
	row.Children(func() {
		if hasClock {
			kit.Text(ctx, clock, t.Text.Xs).TextColor(t.Muted).SingleLine()
		}
		if label != "" {
			kit.Text(ctx, label, t.Text.Xs).TextColor(t.Muted).SingleLine()
		}
		if retryable {
			retry := kit.Button(ctx, "重试", kit.ButtonOpts{Variant: kit.Ghost, Size: kit.SizeSm}).
				Label("重试")
			if retry.Clicked() {
				onUI(c.window, func() { c.sendText(text) })
			}
		}
	})
}
