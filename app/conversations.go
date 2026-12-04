package main

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"graph/app/gwui/kit"
	gwtheme "graph/app/gwui/theme"
)

type conversationSummary struct {
	ID                string `json:"id"`
	Role              string `json:"role"`
	ArchivedAt        *int64 `json:"archivedAt"`
	ProjectArchivedAt *int64 `json:"projectArchivedAt"`
	Title             string `json:"title"`
	ProjectID         string `json:"projectId"`
	Status            string `json:"status"`
	OpenQuestions     int    `json:"openQuestions"`
	UpdatedAt         int64  `json:"updatedAt"`
}

type questionOptions struct {
	Prompt   string   `json:"prompt"`
	Options  []string `json:"options"`
	Multiple bool     `json:"multiple"`
}

type openQuestion struct {
	ID        string          `json:"id"`
	Kind      string          `json:"kind"`
	Status    string          `json:"status"`
	Suspended bool            `json:"suspended"`
	TaskID    string          `json:"taskId"`
	Owner     string          `json:"owner"`
	Data      questionOptions `json:"data"`
}

func (q openQuestion) open() bool {
	return q.Status != "resolved" && (q.Suspended || q.Status == "open" || q.Status == "waiting")
}

type conversationBody struct {
	Messages  []transcriptMessage `json:"messages"`
	Questions []openQuestion      `json:"questions"`
	Paused    bool                `json:"paused"`
}

func (c conversationSummary) ArchivedAtPresent() bool { return c.ArchivedAt != nil }

func (c conversationSummary) ProjectArchived() bool { return c.ProjectArchivedAt != nil }

func parseConversations(payload []byte) ([]conversationSummary, error) {
	list := []conversationSummary{}
	if len(strings.TrimSpace(string(payload))) == 0 {
		return list, nil
	}
	if err := json.Unmarshal(payload, &list); err != nil {
		return nil, err
	}
	return list, nil
}

func parseConversationRaw(payload []byte) ([]transcriptMessage, error) {
	var body struct {
		Messages []transcriptMessage `json:"messages"`
	}
	if len(strings.TrimSpace(string(payload))) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(payload, &body); err != nil {
		return nil, err
	}
	return body.Messages, nil
}

func parseConversationMessages(payload []byte) ([]transcriptMessage, error) {
	var body conversationBody
	if err := json.Unmarshal(payload, &body); err != nil {
		return nil, err
	}
	var legacy struct {
		Messages []struct {
			Data map[string]any `json:"data"`
		} `json:"messages"`
	}
	_ = json.Unmarshal(payload, &legacy)
	spoken := []transcriptMessage{}
	for index, message := range body.Messages {
		if strings.TrimSpace(message.Text) == "" {
			continue
		}
		if index < len(legacy.Messages) {
			if receipt, _ := legacy.Messages[index].Data["reloadReceipt"].(bool); receipt {
				continue
			}
		}
		if message.Role != "user" && message.Role != "assistant" && message.Role != "tool" &&
			message.Kind != "verification_draft" && message.Kind != "notice" {
			continue
		}
		spoken = append(spoken, message)
	}
	return spoken, nil
}

func parseConversationBody(payload []byte) (conversationBody, error) {
	var body conversationBody
	if err := json.Unmarshal(payload, &body); err != nil {
		return body, err
	}
	return body, nil
}

func (c *chatState) answer(question openQuestion, value string) {
	body := map[string]any{
		"questionId": question.ID,
		"answer":     map[string]string{"type": "respond", "value": value},
		"requestId":  "native-" + question.ID + "-" + strconv.FormatInt(time.Now().UnixNano(), 36),
	}
	if _, err := c.api.post("/api/tasks/"+question.TaskID+"/answer", body); err != nil {
		c.failUser("回答失败：" + err.Error())
		return
	}
	c.status = ""
	c.refresh()
	c.frame()
}

func (c *chatState) busy() bool {
	return c.roundPhase().busy()
}

func (c *chatState) send() {
	c.sendText(c.draftForSend())
}

func (c *chatState) sendText(text string) {
	text = stripSpace(text)
	if text == "" {
		return
	}
	// A draft has no conversation behind it yet: the first message creates one,
	// and the shell owns that create.
	if c.draftSend != nil {
		send := c.draftSend
		go send(c, text)
		return
	}
	// The source is set when the chat is installed and does not change under a
	// send, so reading the pair here is safe; the fields cleared below are not.
	if c.active == "" || c.source == nil {
		return
	}
	source := c.source
	if err := source.Send(c, text); err != nil {
		onUI(c.window, func() { c.failUser("发送失败：" + err.Error()) })
		return
	}
	onUI(c.window, func() {
		c.clearDraftIf(text)
		c.attachments = nil
		c.focusComposer = true
		c.status = ""
		c.problem = ""
	})
	c.refresh()
	if c.source.Follows() {
		go c.follow()
	}
}

func (c *chatState) follow() {
	for attempt := 0; attempt < 450; attempt++ {
		time.Sleep(400 * time.Millisecond)
		c.refresh()
		if c.followDone.Load() {
			return
		}

	}
}

// followVerdict is what one poll decides about a reply that is still arriving.
type followVerdict struct {
	empty bool
	done  bool
}

func (c *chatState) refresh() {
	source := readShell(c.window, func() agentChatSource {
		if c.source == nil && c.active != "" {
			c.source = newConversationChatSource(c.api, c.active)
		}
		return c.source
	})
	if source == nil {
		return
	}
	if _, err := source.Refresh(c); err != nil {
		onUI(c.window, func() { c.failRead("连接中断，正在重连") })
	}
}

func (c *chatState) open(id string) {
	c.openSource(newConversationChatSource(c.api, id))
}

// openDraft opens the empty composer of a thread that does not exist yet. It has
// no source on purpose: every read path would ask the daemon about an ID it has
// never heard of, and the only thing that exists here is what the reader types.
func (c *chatState) openDraft(id string) {
	c.active = id
	c.source = nil
	c.messages = nil
	c.fingerprint = ""
	c.loading = false
	c.status = ""
	c.problem = ""
	c.connection = ""
	c.questions = nil
	c.artifacts = nil
	c.tasks = nil
	c.paused = false
}

// refreshAfterCreate reads the conversation the draft became. The create already
// carried the first message, so this is a plain load of the new thread.
func (c *chatState) refreshAfterCreate() {
	if c.source == nil && c.active != "" {
		c.source = newConversationChatSource(c.api, c.active)
	}
	if c.source == nil {
		return
	}
	_, _ = c.source.Refresh(c)
	onUI(c.window, func() { c.frame() })
}

func (c *chatState) openSource(source agentChatSource) {
	c.source = source
	c.active = source.Key()
	c.messages = nil
	c.fingerprint = ""
	c.status = ""
	c.loading = true
	c.questions = nil
	c.artifacts = nil
	c.tasks = nil
	err := source.Load(c)
	c.loading = false
	if err != nil && c.status == "" {
		c.failRead("连接中断，正在重连")
	}
}

func countLabel(count int) string {
	return strconv.Itoa(count) + " 次"
}

func (c *chatState) frame() {
	if c.window != nil {
		c.window.Update(func() {})
	}
}

func (c *chatState) view(ctx *ui.Context) {
	t, th := gwtheme.Of(ctx), ctx.Theme()
	// A frame draws each picture once; counting per frame keeps the number meaningful.
	c.pictureCount = 0
	c.keepFresh(ctx)
	ui.Column(ctx).Fill().Children(func() {
		c.transcript(ctx)
		c.connectionStrip(ctx)
		c.noticeStrip(ctx)
		bottom := ui.Column(ctx).FillWidth()
		bottom.Children(func() {
			if _, last := c.list.Visible(); last >= 0 && !c.list.AtEnd() {
				button := ui.Box(ctx).Size(th.Space(7), th.Space(7)).Radius(t.Radius.Full).
					Background(t.Background).Border(gwtheme.Hairline, t.Input).Center().
					Label("回到最新").Tooltip("回到最新").Focusable()
				button.Attach(ui.AnchorTop, ui.AnchorBottom).Top(-th.Space(1.5))
				kit.Elevate(ctx, button, gwtheme.ShadowXs)
				button.OnClick(func() { c.list.ScrollToEnd() })
				button.Children(func() {
					ui.Icon(ctx, iconDown).Size(gwtheme.Icon, gwtheme.Icon).TextColor(t.Muted)
				})
			}
			c.composer(ctx)
		})
	})
}

// connectionStrip reports a transport failure beside the chat instead of inside the composer.
// It sits above the input because the transcript is what is stale, and it disappears the moment
// a read succeeds.
func (c *chatState) connectionStrip(ctx *ui.Context) {
	if c.connection == "" {
		return
	}
	t, th := gwtheme.Of(ctx), ctx.Theme()
	ui.Row(ctx).FillWidth().AlignItems(ui.Center).Gap(th.Space(1.5)).
		Padding(th.Space(0.75), th.Space(2)).Radius(t.Radius.Md).
		Background(t.Card).Border(gwtheme.Hairline, t.Border).Children(func() {
		kit.Text(ctx, c.connection, t.Text.Xs).TextColor(t.Muted).FillWidth().SingleLine().Ellipsis("…")
	})
}

// noticeStrip is the standing state of the conversation, drawn in the chat column so the default
// board shows it. A paused round used to be reported only through status, which every successful
// read clears and only a board panel the default layout does not place ever painted, so pausing
// looked like nothing happened. Resume lives here too: the composer button turns back into send as
// soon as the draft has text, and a paused round must stay resumable then.
type conversationNotice struct {
	text   string
	resume bool
}

func (c *chatState) notice() conversationNotice {
	if c.paused {
		return conversationNotice{text: pauseNoticeText, resume: true}
	}
	return conversationNotice{text: c.pending}
}

func (c *chatState) noticeStrip(ctx *ui.Context) {
	notice := c.notice()
	if notice.text == "" {
		return
	}
	t, th := gwtheme.Of(ctx), ctx.Theme()
	colors := noticeColors(t, c.paused)
	ui.Row(ctx).FillWidth().AlignItems(ui.Center).Gap(th.Space(1.5)).
		Padding(th.Space(0.75), th.Space(2)).Radius(t.Radius.Md).
		Background(colors.background).Border(gwtheme.Hairline, colors.border).Children(func() {
		ui.Icon(ctx, colors.icon).Size(gwtheme.IconSm, gwtheme.IconSm).TextColor(colors.foreground)
		kit.Text(ctx, notice.text, t.Text.Xs).TextColor(colors.foreground).FillWidth().Grow(1).SingleLine().Ellipsis("…")
		if notice.resume {
			if kit.Button(ctx, "继续", kit.ButtonOpts{Variant: kit.Ghost, Size: kit.SizeSm}).Clicked() {
				go c.setPaused(false)
			}
		}
	})
}

// noticeColor is the palette one standing state paints with.
type noticeColor struct {
	background ui.Color
	border     ui.Color
	foreground ui.Color
	icon       *ui.SVG
}

// noticeColors keeps a paused round loud and a request in flight quiet, so the strip never reads
// as a failure the user caused.
func noticeColors(t gwtheme.Tokens, paused bool) noticeColor {
	if paused {
		return noticeColor{background: t.WarningBg, border: t.WarningBorder, foreground: t.WarningText, icon: iconPause}
	}
	return noticeColor{background: t.Card, border: t.Border, foreground: t.Muted, icon: iconSpark}
}

func (c *chatState) transcript(ctx *ui.Context) {
	t, th := gwtheme.Of(ctx), ctx.Theme()
	spoken, _ := splitCollabMessages(c.messages)
	if len(spoken) == 0 {
		if c.loading {
			skeletonChatTranscript(ctx)
			return
		}
		message, hint := "还没有对话", "在下面输入第一条消息"
		ui.Column(ctx).Grow(1).Center().Children(func() {
			kit.Text(ctx, message, t.Text.Base).TextColor(t.Muted)
			kit.Text(ctx, hint, t.Text.Sm).TextColor(t.Muted)
		})
		return
	}
	rows := chatFoldRows(c.runs())
	c.list.Key = func(row int) any { return rows[row].key }
	fade := ui.Box(ctx).Grow(1).FillWidth()
	fade.Children(func() {
		list := ui.List(ctx, &c.list, len(rows), func(index int) {
			row := rows[index]
			switch row.kind {
			case "tools":
				c.toolRow(ctx, row.run)
			case "fold":
				c.foldRow(ctx, row)
			default:
				c.messageRow(ctx, row.run.messages[0])
			}
		})
		top, bottom := c.track.insets()
		list.Grow(1).Padding(top, th.Space(4), th.Space(4)+bottom, th.Space(4)).Gap(th.Space(3)).
			TrackScroll(&c.track.ScrollState)
		list.MaskLinearGradient(c.track.mask()).
			Draw(func(p *ui.Painter, r ui.Rect) { c.track.viewport = r.H })
	})
	first, last := c.list.Visible()
	c.listFirst, c.listLast = first, last
	if c.historySettle > 0 {
		c.historySettle--
	} else if historyDue(first, last, 0, c.historyLoading) {
		c.ensureHistory()
	}
}

func messageClock(millis int64) string {
	// All chat timestamps share the one relative-date formatter: assistant and
	// user bubbles, notices and collaboration events call this helper. The
	// formatter owns the calendar rules and the empty state for missing data.
	return relativeTimeFromMillis(millis, time.Now())
}

func copyMessage(text string) {
	_ = mygo.Clipboard.Write(transfer.TextData(text))
}

type composerMode int

const (
	composerSend composerMode = iota
	composerPause
	composerResume
)

func (c *chatState) composerMode() composerMode {
	if c.source != nil && !c.source.Capabilities().Pause {
		return composerSend
	}
	if c.busy() && !c.paused {
		return composerPause
	}
	if c.paused && strings.TrimSpace(c.draft) == "" {
		return composerResume
	}
	return composerSend
}

func (c *chatState) composer(ctx *ui.Context) {
	t, th := gwtheme.Of(ctx), ctx.Theme()
	ui.Column(ctx).Padding(th.Space(3), th.Space(4), th.Space(3), th.Space(4)).Children(func() {
		menuSlot := ui.Column(ctx).FillWidth()
		menuSlot.Children(func() {
			if c.menuTrigger == nil {
				ui.Box(ctx).Height(0)
				return
			}
			c.composerMenuView(ctx, c.composerMenuItems(c.menuTrigger))
			ui.Box(ctx).Height(th.Space(1.5))
		})
		card := ui.Column(ctx).FillWidth().Padding(th.Space(3)).Gap(th.Space(2)).
			Radius(t.Radius.X2l).Background(t.Background).Border(gwtheme.Stroke, t.Input).Clip()
		kit.Elevate(ctx, card, composerShadow)
		card.Children(func() {
			if len(c.attachments) > 0 {
				c.attachmentStrip(ctx)
			}
			if strings.Contains(c.draft, "$") {
				c.ensureComposerSkills()
			}
			// The hint rotates, so the composer asks for the frame that shows the next
			// one, once per hint rather than every frame: a wake re-registered on every
			// render would keep the window repainting for as long as it is open.
			c.composerPlacedAt(ctx.Now())
			if !c.hintWokeAt.Equal(c.hintWakeAt) {
				c.hintWokeAt = c.hintWakeAt
				ctx.After(c.hintWakeAt.Sub(ctx.Now()))
			}
			field := kit.TextArea(ctx, &c.draft, kit.InputOpts{Placeholder: c.composerPlaceholderAt(ctx.Now()), Bare: true})
			field.Label("消息").FillWidth().PaddingX(th.Space(0.5)).Lines(2, 6)
			field.OnPaste(func(text string) bool { return c.handleComposerPaste(ctx, text) })
			field.TextRanges(composerTextRanges(composerTokens(c.draft, c.composerSkillNames()))...)
			if c.focusComposer {
				field.Focus()
				c.focusComposer = false
			}
			field.OnTextKey(func(k ui.TextKey) bool {
				if c.composerMenuKey(k) {
					return true
				}
				if k.Key != ui.KeyEnter || k.Mods != 0 {
					return false
				}
				text := strings.TrimSpace(k.Text())
				if text == "" {
					return true
				}
				go c.sendText(text)
				k.SetText("")
				return true
			})
			if c.problem != "" {
				kit.Text(ctx, c.problem, t.Text.Xs).TextColor(t.Danger).FillWidth().SingleLine().Ellipsis("…")
			}
			ui.Row(ctx).FillWidth().AlignItems(ui.Center).Gap(th.Space(1.5)).Children(func() {
				if c.source != nil && c.source.Capabilities().Attachments {
					c.attachmentButton(ctx)
				} else {
					composerPlaceholder(ctx, iconClip, "附件")
				}
				ui.Spacer(ctx)
				if c.source == nil || c.source.Capabilities().ModelChip {
					c.modelChip(ctx)
				}
				composerPlaceholder(ctx, iconMic, "语音")
				c.composerButton(ctx)
			})
			c.composerTrackTrigger(field)
		})
	})
}

// composerHints are the lines the empty composer rotates through. Each one names a
// thing the composer can actually do, so the rotation teaches the field rather than
// decorating it.
var composerHints = []string{
	"想问什么？  @ 文件，$ 技能，/ 命令",
	"输入 @ 可以从项目里挑一个文件",
	"输入 $ 可以点名一个技能",
	"输入 / 可以调用一条命令",
	"Enter 发送，Shift+Enter 换行",
}

// composerHintEvery is how long one hint holds. Long enough to read a short line,
// short enough that a second visit to an empty composer shows a different one.
const composerHintEvery = 8 * time.Second

// composerHintClock is the moment the rotation reads. It is one function so a test
// can state the moment instead of waiting for it.
var composerHintClock = func() time.Time { return time.Now() }

// composerPlaceholderAt is the hint showing at a given moment. It is a pure function
// of the moment, so a redraw inside one turn cannot change it.
func (c *chatState) composerPlaceholderAt(at time.Time) string {
	if len(composerHints) == 0 {
		return ""
	}
	index := int(at.UnixNano()/int64(composerHintEvery)) % len(composerHints)
	if index < 0 {
		index += len(composerHints)
	}
	return composerHints[index]
}

func (c *chatState) composerPlaceholder() string {
	return c.composerPlaceholderAt(composerHintClock())
}

// composerPlacedAt records when the composer was drawn and asks the window for the
// frame that shows the next hint. Without the wake the rotation would only advance
// when something else repainted the window.
func (c *chatState) composerPlacedAt(at time.Time) {
	c.hintWakeAt = at.Truncate(composerHintEvery).Add(composerHintEvery)
}

// failUser reports something the user did or must decide: a rejected send, a failed confirm.
// It belongs in the composer, next to the action that produced it.
func (c *chatState) failUser(text string) {
	c.status = text
	c.problem = text
}

// failRead reports that the console could not reach the daemon. That is a transport fact the
// poll retries on its own, so it lives in connection - a strip beside the chat - and never in
// the composer: writing it there printed a red URL under the input every time a reload dropped
// the socket, and the one-second poll put it straight back.
func (c *chatState) failRead(text string) {
	c.status = text
	c.connection = text
}

// clearReadFailure drops a transport complaint once a read succeeds, so a single reload cannot
// leave a permanent warning on a healthy conversation.
func (c *chatState) clearReadFailure() {
	if c.connection != "" {
		c.connection = ""
	}
}

func (c *chatState) composerTrackTrigger(field ui.Element) {
	if c.pendingCaret >= 0 {
		field.SetTextSelection(c.pendingCaret, c.pendingCaret)
		c.caret = c.pendingCaret
		c.pendingCaret = -1
	} else if _, end := field.TextSelection(); end >= 0 {
		c.caret = end
	}
	trigger := detectComposerTrigger(c.draft, c.caret)
	if trigger != nil && c.menuDismissed == c.draft {
		trigger = nil
	}
	if trigger == nil {
		c.menuTrigger = nil
		c.menuActive = 0
		c.menuDismissed = ""
		return
	}
	if c.menuTrigger == nil || c.menuTrigger.kind != trigger.kind || c.menuTrigger.query != trigger.query {
		c.menuActive = 0
	}
	c.menuTrigger = trigger
	c.ensureComposerPaths()
	c.ensureComposerSkills()
}

func composerPlaceholder(ctx *ui.Context, icon *ui.SVG, label string) {
	t, th := gwtheme.Of(ctx), ctx.Theme()
	ui.Box(ctx).Size(th.Space(7), th.Space(7)).Radius(t.Radius.Md).Center().
		Label(label).Tooltip(label + "（即将支持）").Children(func() {
		ui.Icon(ctx, icon).Size(gwtheme.Icon, gwtheme.Icon).TextColor(t.Muted)
	})
}

func (c *chatState) modelChip(ctx *ui.Context) {
	t, th := gwtheme.Of(ctx), ctx.Theme()
	text := "模型"
	if label := c.modelChipLabel(); label != "" {
		text = label
	}
	chip := ui.Row(ctx).Gap(th.Space(1)).PaddingX(th.Space(1)).AlignItems(ui.Center).Label("模型").
		Focusable().Radius(t.Radius.Sm)
	if c.modelPicker.open {
		chip.Background(t.Hover)
	}
	chip.OnClick(func() {
		c.modelPicker.open = !c.modelPicker.open
		c.modelPicker.pending = nil
		c.modelPicker.focus = c.modelPicker.open
		c.frame()
	})
	chip.Children(func() {
		ui.Icon(ctx, iconSpark).Size(gwtheme.IconSm, gwtheme.IconSm).TextColor(t.Muted)
		kit.Text(ctx, text, t.Text.Sm).FontWeight(500).TextColor(t.Muted).SingleLine()
		ui.Icon(ctx, iconChevron).Size(gwtheme.IconXs, gwtheme.IconXs).TextColor(t.Muted)
	})
	c.modelPickerOverlay(ctx, chip)
}

func (c *chatState) composerButton(ctx *ui.Context) {
	t, th := gwtheme.Of(ctx), ctx.Theme()
	mode := c.composerMode()
	icon, label := iconSend, "发送"
	switch mode {
	case composerPause:
		icon, label = iconPause, "暂停"
	case composerResume:
		icon, label = iconPlay, "继续"
	}
	color := t.PrimaryText
	button := ui.Box(ctx).Size(th.Space(9), th.Space(9)).Radius(t.Radius.Full).Center().
		Label(label).Tooltip(label).Focusable().Background(t.Primary)
	if mode == composerSend && c.draftForSend() == "" {
		color = t.Muted
		button.Background(t.Hover)
	}
	button.OnClick(func() {
		switch mode {
		case composerPause:
			go c.setPaused(true)
		case composerResume:
			go c.setPaused(false)
		default:
			// The draft belongs to the composer field, which writes it on this thread.
			// Reading it here and handing the text to the goroutine is what keeps the
			// send path from reading a string while the reader types into it.
			text := c.draftForSend()
			go c.sendText(text)
		}
	})
	button.Children(func() {
		ui.Icon(ctx, icon).Size(gwtheme.Icon, gwtheme.Icon).TextColor(color)
	})
}

// draftForSend is the text the send path sends, read under the same lock the
// composer field writes with. The button starts a goroutine, so reading draft
// directly there is one goroutine reading what the field writes.
func (c *chatState) draftForSend() string {
	c.draftMu.Lock()
	defer c.draftMu.Unlock()
	return strings.TrimSpace(c.draft)
}

// setDraft writes the draft from anywhere that is not the field itself.
func (c *chatState) setDraft(text string) {
	c.draftMu.Lock()
	c.draft = text
	c.draftMu.Unlock()
}

// clearDraftIf still clears the draft when it still holds text, which is how a
// successful send clears what the reader typed and nothing they typed since.
func (c *chatState) clearDraftIf(text string) {
	c.draftMu.Lock()
	if stripSpace(c.draft) == text {
		c.draft = ""
	}
	c.draftMu.Unlock()
}
