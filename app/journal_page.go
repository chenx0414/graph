package main

import (
	"encoding/json"
	"net/url"
	"strconv"

	"github.com/egoist/mygo/ui"
	"graph/app/gwui/kit"
	gwtheme "graph/app/gwui/theme"
)

const (
	journalPageID    = "journal"
	journalPageTitle = "Agent Journal"
)

// journalEntry is one fact on the timeline, as the daemon reports it. The console
// never derives an entry from anything else: the page is a view of stored state.
type journalEntry struct {
	Cursor            int64  `json:"cursor"`
	Kind              string `json:"kind"`
	Type              string `json:"type"`
	At                int64  `json:"at"`
	ProjectID         string `json:"projectId"`
	ProjectName       string `json:"projectName"`
	Conversation      string `json:"conversationId"`
	ConversationTitle string `json:"conversationTitle"`
	TaskID            string `json:"taskId"`
	NodeID            string `json:"nodeId"`
	Summary           string `json:"summary"`
}

type journalProject struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type journalPayload struct {
	Entries          []journalEntry   `json:"entries"`
	ActiveOperations int              `json:"activeOperations"`
	Truncated        bool             `json:"truncated"`
	Projects         []journalProject `json:"projects"`
}

// journalState holds what the page shows and the filters that produced it. The
// filters are part of the request, so the page can never show a narrowed view the
// daemon did not build.
type journalState struct {
	entries    []journalEntry
	projects   []journalProject
	active     int
	truncated  bool
	kind       string
	project    string
	loaded     bool
	loading    bool
	failure    string
	generation int
}

// journalPageActions is the read-only affordance list. It is empty on purpose,
// and the test pins that: the journal answers questions, it does not change
// state.
func journalPageActions() []string {
	return nil
}

var journalKinds = []string{"", "operation", "problem", "tool", "node", "work", "change", "conversation"}

func journalKindLabel(kind string) string {
	switch kind {
	case "":
		return "全部"
	case "operation":
		return "operation"
	case "problem":
		return "问题"
	case "tool":
		return "工具"
	case "node":
		return "节点"
	case "work":
		return "任务"
	case "change":
		return "改动"
	case "conversation":
		return "会话"
	}
	return kind
}

func (s *shellState) ensureJournal() {
	if s.conversationDataBlocked() {
		return
	}
	if s.journal == nil {
		s.journal = &journalState{}
	}
	if s.journal.loaded || s.journal.loading {
		return
	}
	s.journal.loading = true
	s.journal.generation++
	go s.loadJournal(s.journal.generation)
}

func (s *shellState) loadJournal(generation int) {
	query := url.Values{}
	if s.journal != nil {
		if s.journal.kind != "" {
			query.Set("kind", s.journal.kind)
		}
		if s.journal.project != "" {
			query.Set("projectId", s.journal.project)
		}
	}
	path := "/api/journal"
	if encoded := query.Encode(); encoded != "" {
		path += "?" + encoded
	}
	payload, err := s.api.get(path)
	var parsed journalPayload
	if err == nil {
		err = json.Unmarshal(payload, &parsed)
	}
	onUI(s.window, func() {
		state := s.journal
		if state == nil || state.generation != generation {
			return
		}
		state.loading = false
		state.loaded = true
		if err != nil {
			state.failure = readFailureText(err, "日志")
			state.entries = nil
			s.frame()
			return
		}
		state.failure = ""
		state.entries = parsed.Entries
		state.projects = parsed.Projects
		state.active = parsed.ActiveOperations
		state.truncated = parsed.Truncated
		s.frame()
	})
}

// journalReload asks the daemon again after a filter changed. It reuses the same
// load path so a filtered page is always the daemon's answer.
func (s *shellState) journalReload() {
	if s.journal == nil {
		return
	}
	s.journal.loaded = false
	s.journal.loading = false
	s.ensureJournal()
}

func (s *shellState) panelJournal(ctx *ui.Context) {
	t, th := gwtheme.Of(ctx), ctx.Theme()
	state := s.journal
	if state == nil {
		s.boardNote(ctx, "还没有读到日志。")
		return
	}
	ui.Column(ctx).Gap(th.Space(1.5)).Children(func() {
		kit.Text(ctx, journalPageTitle, t.Text.Lg).FontWeight(600).TextColor(t.Foreground)
		s.journalSummaryLine(ctx, t, state)
		s.journalFilters(ctx, t, state)
		if state.failure != "" {
			kit.Text(ctx, state.failure, t.Text.Sm).TextColor(t.Danger)
			return
		}
		if !state.loaded {
			kit.Text(ctx, "正在读取…", t.Text.Sm).TextColor(t.Muted)
			kit.SkeletonLine(ctx, 28, th.Space(1.75))
			return
		}
		if len(state.entries) == 0 {
			s.journalEmpty(ctx, t, state)
			return
		}
		for _, entry := range state.entries {
			s.journalRow(ctx, t, entry)
		}
		if state.truncated {
			kit.Text(ctx, "只显示最近的记录，用上面的筛选缩小范围。", t.Text.Xs).TextColor(t.Muted)
		}
	})
}

func (s *shellState) journalSummaryLine(ctx *ui.Context, t gwtheme.Tokens, state *journalState) {
	line := "现在没有正在运行的 operation"
	if state.active == 1 {
		line = "1 个 operation 仍在运行"
	} else if state.active > 1 {
		line = strconv.Itoa(state.active) + " 个 operation 仍在运行"
	}
	color := t.Muted
	if state.active > 0 {
		color = t.Attention
	}
	kit.Text(ctx, line, t.Text.Sm).TextColor(color)
}

func (s *shellState) journalFilters(ctx *ui.Context, t gwtheme.Tokens, state *journalState) {
	ui.Row(ctx).Gap(ctx.Theme().Space(1)).Wrap().Children(func() {
		for _, kind := range journalKinds {
			value := kind
			label := "只看 " + journalKindLabel(value)
			if value == "" {
				label = "全部"
			}
			opts := kit.ButtonOpts{Variant: kit.Ghost, Size: kit.SizeSm}
			if state.kind == value {
				opts.Variant = kit.Secondary
			}
			if kit.Button(ctx, label, opts).Clicked() {
				state.kind = value
				s.journalReload()
			}
		}
		if state.project != "" {
			if kit.Button(ctx, "项目 "+state.project+" ×", kit.ButtonOpts{Variant: kit.Secondary, Size: kit.SizeSm}).Clicked() {
				state.project = ""
				s.journalReload()
			}
		}
	})
}

func (s *shellState) journalEmpty(ctx *ui.Context, t gwtheme.Tokens, state *journalState) {
	if state.kind != "" || state.project != "" {
		s.boardNote(ctx, "这个筛选下还没有记录："+journalKindLabel(state.kind)+"。")
		return
	}
	s.boardNote(ctx, "还没有记录：这里只显示仓库里真实发生过的事件。")
}

func (s *shellState) journalRow(ctx *ui.Context, t gwtheme.Tokens, entry journalEntry) {
	th := ctx.Theme()
	ui.Column(ctx).Gap(th.Space(0.5)).Padding(th.Space(1.5), th.Space(2)).Radius(t.Radius.Md).
		Background(t.Card).Border(gwtheme.Hairline, t.Border).Children(func() {
		ui.Row(ctx).Gap(th.Space(1.5)).AlignItems(ui.Center).Children(func() {
			kit.Text(ctx, journalKindLabel(entry.Kind), t.Text.Xs).TextColor(journalKindColor(t, entry.Kind))
			project := entry.ProjectName
			if project == "" {
				project = "（主控）"
			}
			kit.Text(ctx, project, t.Text.Xs).TextColor(t.Muted).SingleLine().Ellipsis("…")
			ui.Spacer(ctx)
			kit.Text(ctx, messageClock(entry.At), t.Text.Xs).TextColor(t.Muted)
		})
		kit.Text(ctx, entry.Summary, t.Text.Sm).TextColor(t.Foreground).SingleLine().Ellipsis("…")
		if entry.NodeID != "" || entry.ConversationTitle != "" {
			detail := ""
			if entry.NodeID != "" {
				detail = "节点 " + entry.NodeID
			}
			if entry.ConversationTitle != "" {
				if detail != "" {
					detail += " · "
				}
				detail += entry.ConversationTitle
			}
			kit.Text(ctx, detail, t.Text.Xs).TextColor(t.Muted).SingleLine().Ellipsis("…")
		}
	})
}

func journalKindColor(t gwtheme.Tokens, kind string) ui.Color {
	switch kind {
	case "problem":
		return t.Danger
	case "operation":
		return t.Attention
	}
	return t.Muted
}
