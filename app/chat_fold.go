package main

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
	"graph/app/gwui/kit"
	gwtheme "graph/app/gwui/theme"
)

// chatRow is one rendered line of the transcript list: a single message, a
// folded tool run, or the fold that gathers the steps preceding a final answer.
type chatRow struct {
	kind    string // "message", "tools" or "fold"
	run     transcriptRun
	steps   []transcriptRun
	key     string
	foldKey string
}

func chatRowForRun(run transcriptRun) chatRow {
	kind := "message"
	if run.tools {
		kind = "tools"
	}
	return chatRow{kind: kind, run: run, key: fmt.Sprint(runIdentity(run))}
}

func chatRowUserRun(run transcriptRun) bool {
	return !run.tools && len(run.messages) == 1 && run.messages[0].Role == "user"
}

func chatRowAnswerRun(run transcriptRun) bool {
	return !run.tools && len(run.messages) == 1 && run.messages[0].Role == "assistant"
}

// chatRowStepRun is one operating note inside a round: the RSI reload report,
// the background notice that a tool finished, and the activity line the Agent
// narrates while it works. They are evidence about the work, not something the
// user or the Agent said, so they belong inside the folded steps even when the
// round has no final answer to fold them under.
func chatRowStepRun(run transcriptRun) bool {
	if run.tools || len(run.messages) != 1 {
		return false
	}
	message := run.messages[0]
	if message.Role == "activity" {
		return true
	}
	return message.Role == "system" && (message.Kind == "rsi" || message.Kind == "notice")
}

// chatFoldRows groups each round from its user message to the final answer,
// gathering the interim thoughts and tool runs that came before that answer
// into one collapsed fold. A round whose answer is still streaming keeps its
// steps open, so the reader sees the work while it happens.
func chatFoldRows(runs []transcriptRun) []chatRow {
	rows := make([]chatRow, 0, len(runs))
	for index := 0; index < len(runs); {
		run := runs[index]
		if !chatRowUserRun(run) {
			rows = append(rows, chatRowForRun(run))
			index++
			continue
		}
		rows = append(rows, chatRowForRun(run))
		end := index + 1
		for end < len(runs) && !chatRowUserRun(runs[end]) {
			end++
		}
		final := -1
		for probe := end - 1; probe > index; probe-- {
			if chatRowAnswerRun(runs[probe]) && !runActive(runs[probe]) {
				final = probe
				break
			}
		}
		// The fold only appears once the round ends with its final answer. A
		// round whose last run is still a tool keeps its steps in the open.
		if final == end-1 && final > index+1 {
			foldKey := "fold:" + fmt.Sprint(runIdentity(run))
			steps := append([]transcriptRun(nil), runs[index+1:final]...)
			rows = append(rows, chatRow{kind: "fold", steps: steps, key: foldKey, foldKey: foldKey})
			rows = append(rows, chatRowForRun(runs[final]))
			index = end
			continue
		}
		// A round without a final answer - interrupted, or still running - keeps
		// its operating notes folded too, so the conversation stays the two
		// voices and the notes stay one click away.
		steps := []transcriptRun{}
		pending := []transcriptRun{}
		for next := index + 1; next < end; next++ {
			if chatRowStepRun(runs[next]) {
				steps = append(steps, runs[next])
				continue
			}
			pending = append(pending, runs[next])
		}
		if len(steps) > 0 {
			foldKey := "fold:steps:" + fmt.Sprint(runIdentity(run))
			rows = append(rows, chatRow{kind: "fold", steps: steps, key: foldKey, foldKey: foldKey})
		}
		for _, queued := range pending {
			rows = append(rows, chatRowForRun(queued))
		}
		index = end
	}
	return rows
}

func foldDuration(row chatRow, now time.Time) (time.Duration, bool) {
	var first, last int64
	for _, step := range row.steps {
		for _, message := range step.messages {
			if message.CreatedAt <= 0 {
				continue
			}
			if first == 0 || message.CreatedAt < first {
				first = message.CreatedAt
			}
			if message.CreatedAt > last {
				last = message.CreatedAt
			}
		}
	}
	if first == 0 || last <= first {
		return 0, false
	}
	if now.Sub(time.UnixMilli(first)) > runClockWindow {
		return 0, false
	}
	return time.Duration(last-first) * time.Millisecond, true
}

func (c *chatState) foldRow(ctx *ui.Context, row chatRow) {
	t, th := gwtheme.Of(ctx), ctx.Theme()
	open := c.expanded[row.foldKey]
	// The row keeps its short label so the fold stays addressable by its
	// stable name; the rendered text carries the extra timing reading.
	const label = "思考与工具调用"
	shown := label
	if elapsed, ok := foldDuration(row, ctx.Now()); ok {
		shown = label + " · 用时 " + codexWorkedFor(elapsed)
	}
	header := ui.Row(ctx).FillWidth().Height(th.Space(7)).Gap(th.Space(1.5)).AlignItems(ui.Center).
		Label(label).Focusable()
	header.OnClick(func() {
		c.expanded[row.foldKey] = !open
		c.frame()
	})
	header.Children(func() {
		chevron := ui.Icon(ctx, iconChevron).Size(gwtheme.IconXs, gwtheme.IconXs).TextColor(t.Muted)
		if open {
			chevron.Rotate(180)
		}
		kit.Text(ctx, shown, t.Text.Xs).TextColor(t.Muted).SingleLine()
	})
	kit.Separator(ctx, false)
	if !open {
		return
	}
	for _, step := range row.steps {
		if step.tools {
			c.toolRow(ctx, step)
			continue
		}
		c.messageRow(ctx, step.messages[0])
	}
}
