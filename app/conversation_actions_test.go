package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestTheComposerButtonPausesARunningRound(t *testing.T) {
	posted := map[string]string{}
	var postedMu sync.Mutex
	paused := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			payload := make([]byte, 2048)
			read, _ := r.Body.Read(payload)
			postedMu.Lock()
			posted[r.URL.Path] = string(payload[:read])
			postedMu.Unlock()
			switch {
			case strings.HasSuffix(r.URL.Path, "/pause"):
				paused = true
			case strings.HasSuffix(r.URL.Path, "/resume"):
				paused = false
			}
			w.Write([]byte(`{}`))
			return
		}
		if r.URL.Path == "/api/conversations/c1" {
			state := "null"
			if paused {
				state = "true"
			}
			w.Write([]byte(`{"paused":` + state + `,"messages":[{"role":"user","text":"跑一下"},{"role":"assistant","state":"streaming","text":"正在写"}]}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	state := newChatState(server.URL, "tok")
	state.open("c1")
	if !state.busy() {
		t.Fatal("a streaming reply means the round is running")
	}
	tester := newTester(state.view, 760, 620)
	for frame := 0; frame < 3; frame++ {
		render(tester)
	}
	if !tester.HasText("暂停") {
		t.Fatalf("a running round turns the send button into pause, texts %q", tester.Texts())
	}
	if err := tester.Click("暂停"); err != nil {
		t.Fatalf("click 暂停: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for state.status == "" && time.Now().Before(deadline) {
		waitForUI()
		time.Sleep(time.Millisecond)
	}
	postedMu.Lock()
	pauseBody := posted["/api/conversations/c1/pause"]
	resumeBody := posted["/api/conversations/c1/resume"]
	postedMu.Unlock()
	if !contains(pauseBody, "requestId") {
		t.Fatalf("暂停必须打 pause 路由并带 requestId，posts %v", posted)
	}
	if !state.paused || !contains(state.status, "已暂停") {
		t.Fatalf("暂停后状态必须是已暂停，paused %v status %q", state.paused, state.status)
	}
	for frame := 0; frame < 3; frame++ {
		render(tester)
	}
	if !tester.HasText("继续") {
		t.Fatalf("an empty composer resumes a paused round, texts %q", tester.Texts())
	}
	if err := tester.Click("继续"); err != nil {
		t.Fatalf("click 继续: %v", err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for state.paused && time.Now().Before(deadline) {
		waitForUI()
		time.Sleep(time.Millisecond)
	}
	postedMu.Lock()
	resumeBody = posted["/api/conversations/c1/resume"]
	postedMu.Unlock()
	if !contains(resumeBody, "requestId") || state.paused {
		t.Fatalf("继续必须打 resume 路由，posts %v paused %v", posted, state.paused)
	}
}

func TestTheComposerSendsWhilePausedWhenAPromptWaits(t *testing.T) {
	box := &postBox{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && r.URL.Path == "/api/conversations/c1/messages" {
			payload := make([]byte, 2048)
			read, _ := r.Body.Read(payload)
			box.set(string(payload[:read]))
			w.Write([]byte(`{}`))
			return
		}
		w.Write([]byte(`{"paused":true,"messages":[{"role":"assistant","text":"等你决定"}]}`))
	}))
	defer server.Close()

	state := newChatState(server.URL, "tok")
	state.open("c1")
	state.draft = "继续做"
	tester := newTester(state.view, 760, 620)
	for frame := 0; frame < 3; frame++ {
		render(tester)
	}
	if !tester.HasText("发送") {
		t.Fatalf("a prompt in the composer turns the button into send, texts %q", tester.Texts())
	}
	if err := tester.Click("发送"); err != nil {
		t.Fatalf("click 发送: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	posted := box.wait(t, deadline)
	if !contains(posted, "继续做") {
		t.Fatalf("the waiting prompt must be sent, body %q", posted)
	}
}

func TestTheComposerShowsTheReferencePlaceholders(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"messages":[{"role":"assistant","text":"你好"}]}`))
	}))
	defer server.Close()

	state := newChatState(server.URL, "tok")
	state.open("c1")
	tester := newTester(state.view, 760, 620)
	for frame := 0; frame < 3; frame++ {
		render(tester)
	}
	for _, label := range []string{"附件", "语音", "模型"} {
		if !tester.HasText(label) {
			t.Fatalf("the composer shows a placeholder for %q, texts %q", label, tester.Texts())
		}
	}
}

func TestQueuedMessagesCanBeCancelled(t *testing.T) {
	box := &postBox{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "POST" && r.URL.Path == "/api/conversations/c1/messages/m9/cancel":
			payload := make([]byte, 2048)
			read, _ := r.Body.Read(payload)
			box.set(string(payload[:read]))
			w.Write([]byte(`{"cancelled":true}`))
		case r.URL.Path == "/api/conversations/c1":
			w.Write([]byte(`{"messages":[{"id":"m9","role":"user","state":"queued","text":"等下一轮再说"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	state := newChatState(server.URL, "tok")
	state.open("c1")
	if state.busy() {
		t.Fatal("a queued message is not a running round")
	}
	tester := newTester(state.view, 760, 620)
	for frame := 0; frame < 3; frame++ {
		render(tester)
	}
	if !tester.HasText("撤销这条排队消息") {
		t.Fatalf("a queued message must offer the cancel, texts %q", tester.Texts())
	}
	if !tester.HasText("发送") {
		t.Fatalf("an idle round offers the send button, texts %q", tester.Texts())
	}
	if err := tester.Click("撤销这条排队消息"); err != nil {
		t.Fatalf("click 撤销这条排队消息: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	posted := box.wait(t, deadline)
	if !contains(posted, "requestId") {
		t.Fatalf("撤销必须带 requestId，提交体 %q", posted)
	}
	deadline = time.Now().Add(2 * time.Second)
	for state.status == "" && time.Now().Before(deadline) {
		waitForUI()
		time.Sleep(time.Millisecond)
	}
	if state.status != "已撤销排队消息" {
		t.Fatalf("status %q", state.status)
	}
}

func TestPausedStateComesFromTheConversation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"paused":true,"messages":[{"role":"assistant","text":"停着呢"}]}`))
	}))
	defer server.Close()

	state := newChatState(server.URL, "tok")
	state.open("c1")
	if !state.paused {
		t.Fatal("the conversation says it is paused, so the pane must say so")
	}
	tester := newTester(state.view, 760, 620)
	for frame := 0; frame < 3; frame++ {
		render(tester)
	}
	if _, hasResume := tester.Find("继续"); !hasResume {
		t.Fatalf("a paused conversation must offer 继续, texts %q", tester.Texts())
	}
	if _, hasPause := tester.Find("暂停"); hasPause {
		t.Fatalf("a paused conversation must not offer the pause button, texts %q", tester.Texts())
	}
}

func TestTheComposerGrowsWithThePrompt(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"messages":[{"role":"assistant","text":"你好"}]}`))
	}))
	defer server.Close()

	state := newChatState(server.URL, "tok")
	state.open("c1")
	short := frames(newTester(state.view, 760, 620))
	one, ok := short.Find("消息")
	if !ok {
		t.Fatalf("the composer input never rendered, texts %q", short.Texts())
	}
	state.draft = strings.Repeat("这是一段很长的提示词，用来让输入框换行。", 12)
	tall := frames(newTester(state.view, 760, 620))
	many, ok := tall.Find("消息")
	if !ok {
		t.Fatalf("the grown composer input never rendered, texts %q", tall.Texts())
	}
	if many.H <= one.H {
		t.Fatalf("a long prompt must grow the field, one %v many %v", one.H, many.H)
	}
	state.draft = ""
	back := frames(newTester(state.view, 760, 620))
	again, ok := back.Find("消息")
	if !ok {
		t.Fatalf("the shrunk composer input never rendered, texts %q", back.Texts())
	}
	if again.H != one.H {
		t.Fatalf("clearing the prompt shrinks the field back, one %v again %v", one.H, again.H)
	}
}

func TestTheComposerSendsOnEnterAndBreaksLinesWithShift(t *testing.T) {
	sent := make(chan string, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && r.URL.Path == "/api/conversations/c1/messages" {
			payload := make([]byte, 2048)
			read, _ := r.Body.Read(payload)
			sent <- string(payload[:read])
			w.Write([]byte(`{}`))
			return
		}
		w.Write([]byte(`{"messages":[{"role":"assistant","text":"你好"}]}`))
	}))
	defer server.Close()

	state := newChatState(server.URL, "tok")
	state.open("c1")
	tester := frames(newTester(state.view, 760, 620))
	if err := tester.Click("消息"); err != nil {
		t.Fatalf("focus the composer field: %v", err)
	}
	tester.Type("你好")
	tester.Key(0, ui.KeyEnter)
	posted := ""
	select {
	case posted = <-sent:
	case <-time.After(2 * time.Second):
	}
	if !contains(posted, "你好") {
		t.Fatalf("Enter must send the prompt, body %q", posted)
	}
	frames(tester)
	if err := tester.Click("消息"); err != nil {
		t.Fatalf("refocus the composer field: %v", err)
	}
	tester.Type("第一行")
	tester.Key(ui.Shift, ui.KeyEnter)
	tester.Type("第二行")
	frames(tester)
	if !strings.Contains(state.draft, "\n") {
		t.Fatalf("Shift+Enter must break the line, draft %q", state.draft)
	}
}

func TestTheModelModuleSwitchesTheConversationModel(t *testing.T) {
	var postedMu sync.Mutex
	posted := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && r.URL.Path == "/api/conversations/c1/model" {
			payload := make([]byte, 2048)
			read, _ := r.Body.Read(payload)
			postedMu.Lock()
			posted = string(payload[:read])
			postedMu.Unlock()
			w.Write([]byte(`{"model":"opencode-go:deepseek"}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	chat := newChatState(server.URL, "tok")
	chat.active = "c1"
	chat.models = []modelChoice{
		{id: "command-goat:deepseek/deepseek-v4.1-flash", thinking: "high", available: []string{"high", "low"}},
		{id: "opencode-go:deepseek", thinking: "medium", available: []string{"medium"}},
	}
	state := newShellState(server.URL, "tok")
	state.chat = chat
	state.activeID = "c1"
	state.board.pages = []boardPage{{ID: "board", Title: boardDefaultTitle, Panels: []boardPanel{{ID: "models", Kind: "models"}}, Layout: boardNode{Kind: "panel", PanelID: "models"}}}
	tester := newTester(state.view, 1100, 760)
	frames(tester)
	if !tester.HasText("模型配置") || !tester.HasText("deepseek-v4.1-flash") || !tester.HasText("deepseek") {
		t.Fatalf("the model module must list the choices, texts %q", tester.Texts())
	}
	if err := tester.Click("medium"); err != nil {
		t.Fatalf("click a thinking level: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		postedMu.Lock()
		sent := posted
		postedMu.Unlock()
		if sent != "" || !time.Now().Before(deadline) {
			break
		}
		waitForUI()
		time.Sleep(time.Millisecond)
	}
	postedMu.Lock()
	sent := posted
	postedMu.Unlock()
	for _, wanted := range []string{`"model":"opencode-go:deepseek"`, `"thinkingLevel":"medium"`, `"requestId"`} {
		if !contains(sent, wanted) {
			t.Fatalf("提交体缺 %q，实际 %q", wanted, sent)
		}
	}
	waitForUI()
	if chat.currentModel != "opencode-go:deepseek" || chat.currentThinking != "medium" {
		t.Fatalf("切模型后状态：model %q thinking %q", chat.currentModel, chat.currentThinking)
	}
}

func TestShortModelName(t *testing.T) {
	cases := map[string]string{
		"command-goat:deepseek/deepseek-v4.1-flash": "deepseek-v4.1-flash",
		"opencode-go:deepseek":                      "deepseek",
		"plain-model":                               "plain-model",
	}
	for id, want := range cases {
		if got := shortModel(id); got != want {
			t.Fatalf("shortModel(%q) = %q, want %q", id, got, want)
		}
	}
}

// postBox carries a request body from the test server's goroutine to the test.
type postBox struct {
	mu   sync.Mutex
	body string
}

func (b *postBox) set(body string) {
	b.mu.Lock()
	b.body = body
	b.mu.Unlock()
}

func (b *postBox) get() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.body
}

func (b *postBox) wait(t *testing.T, deadline time.Time) string {
	t.Helper()
	for {
		if body := b.get(); body != "" || !time.Now().Before(deadline) {
			return body
		}
		waitForUI()
		time.Sleep(time.Millisecond)
	}
}
