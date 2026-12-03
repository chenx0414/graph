package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// f1API is a daemon that lists conversations and records what the console asks
// it to create. A create without a project answers with a chat thread, the way
// the runtime does.
type f1API struct {
	mu       sync.Mutex
	rows     []map[string]any
	created  []map[string]any
	nextID   int
	messages []string
}

func newF1API() *f1API {
	return &f1API{rows: []map[string]any{
		{"id": "g1", "title": "Main", "role": "global", "archivedAt": nil},
		{"id": "p1", "title": "13-Graph", "projectId": "13-Graph", "role": "project", "archivedAt": nil},
	}}
}

func (a *f1API) server(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		rows := append([]map[string]any(nil), a.rows...)
		a.mu.Unlock()
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/conversations":
			body := map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&body)
			a.mu.Lock()
			a.created = append(a.created, body)
			a.nextID++
			id := "chat" + itoa64(int64(a.nextID))
			title := "新对话"
			if text, _ := body["text"].(string); text != "" {
				title = text
			}
			a.rows = append(a.rows, map[string]any{
				"id": id, "title": title, "role": "chat", "projectId": nil, "archivedAt": nil,
			})
			a.mu.Unlock()
			_, _ = w.Write([]byte(`{"conversationId":"` + id + `","taskId":"t-` + id + `","title":"` + title + `"}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/messages"):
			a.mu.Lock()
			a.messages = append(a.messages, r.URL.Path)
			a.mu.Unlock()
			_, _ = w.Write([]byte(`{}`))
		case r.URL.Path == "/api/conversations":
			payload, _ := json.Marshal(rows)
			_, _ = w.Write(payload)
		case strings.HasPrefix(r.URL.Path, "/api/conversations/"):
			id := strings.TrimPrefix(r.URL.Path, "/api/conversations/")
			if strings.HasSuffix(id, "/version") {
				_, _ = w.Write([]byte(`{"version":"v|` + id + `"}`))
				return
			}
			if strings.HasSuffix(id, "/trajectory") || strings.HasSuffix(id, "/artifacts") {
				_, _ = w.Write([]byte(`{}`))
				return
			}
			_, _ = w.Write([]byte(`{"messages":[{"id":"m1","seq":1,"role":"assistant","text":"你好"}]}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func (a *f1API) snapshot() (created []map[string]any, messages []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]map[string]any(nil), a.created...), append([]string(nil), a.messages...)
}

func TestTheSidebarHasNoSeparateNewConversationRow(t *testing.T) {
	api := newF1API()
	api.rows = []map[string]any{{"id": "g1", "title": "Main", "role": "global", "archivedAt": nil}}
	state := newShellState(api.server(t).URL, "tok")
	state.load()
	tester := frames(newTester(state.view, 1440, 900))
	if _, ok := tester.Find("新对话"); ok {
		t.Fatalf("the sidebar still has a separate 新对话 row, texts %q", tester.Texts())
	}
	if !tester.HasText("还没有项目会话") && !tester.HasText("从左侧选择项目") {
		t.Fatalf("the empty sidebar keeps its guidance, texts %q", tester.Texts())
	}
}

func TestClickingMainOnAnEmptySidebarStartsANewDraft(t *testing.T) {
	api := newF1API()
	api.rows = []map[string]any{{"id": "g1", "title": "Main", "role": "global", "archivedAt": nil}}
	state := newShellState(api.server(t).URL, "tok")
	state.load()
	tester := frames(newTester(state.view, 1440, 900))
	if err := tester.Click("Main Agent"); err != nil {
		t.Fatalf("click Main Agent: %v", err)
	}
	frames(tester)
	if !state.draftConversation || state.activeID != draftConversationID {
		t.Fatalf("clicking Main with no conversation must open a new draft, active %q draft %v", state.activeID, state.draftConversation)
	}
	if created, _ := api.snapshot(); len(created) != 0 {
		t.Fatalf("opening the draft must not create a conversation, posts %v", created)
	}
}

func TestClickingMainFromAProjectGoesToMainInsteadOfCreating(t *testing.T) {
	api := newF1API()
	state := newShellState(api.server(t).URL, "tok")
	state.load()
	state.selectConversation("p1")
	tester := frames(newTester(state.view, 1440, 900))
	if err := tester.Click("Main Agent"); err != nil {
		t.Fatalf("click Main Agent: %v", err)
	}
	frames(tester)
	if state.draftConversation || state.activeID != "g1" {
		t.Fatalf("clicking Main from a project opens Main, active %q draft %v", state.activeID, state.draftConversation)
	}
}

// TestANewConversationWaitsForItsFirstMessage pins the interaction: the entry
// opens an empty draft and writes nothing, and the thread is created only when
// the first message is sent, without a project.
func TestClickingMainWhileItIsAlreadyOpenWithConversationsCreatesNothing(t *testing.T) {
	api := newF1API()
	state := newShellState(api.server(t).URL, "tok")
	state.load()
	tester := frames(newTester(state.view, 1440, 900))
	if err := tester.Click("Main Agent"); err != nil {
		t.Fatalf("click Main Agent: %v", err)
	}
	frames(tester)
	if state.draftConversation || state.activeID != "g1" {
		t.Fatalf("Main already open must not start a draft, active %q draft %v", state.activeID, state.draftConversation)
	}
	if created, _ := api.snapshot(); len(created) != 0 {
		t.Fatalf("clicking Main created a conversation: %v", created)
	}
}

func TestLeavingADraftThenClickingMainReturnsToMain(t *testing.T) {
	api := newF1API()
	state := newShellState(api.server(t).URL, "tok")
	state.load()
	state.startDraftConversation()
	state.selectConversation("p1")
	if state.draftConversation {
		t.Fatal("switching to a project must leave the draft scope")
	}
	tester := frames(newTester(state.view, 1440, 900))
	if err := tester.Click("Main Agent"); err != nil {
		t.Fatalf("click Main Agent: %v", err)
	}
	frames(tester)
	if state.activeID != "g1" || state.draftConversation {
		t.Fatalf("Main must open after a project, active %q draft %v", state.activeID, state.draftConversation)
	}
	if created, _ := api.snapshot(); len(created) != 0 {
		t.Fatalf("returning to Main created a conversation: %v", created)
	}
}

func TestANewConversationWaitsForItsFirstMessage(t *testing.T) {
	api := newF1API()
	api.rows = []map[string]any{{"id": "g1", "title": "Main", "role": "global", "archivedAt": nil}}
	state := newShellState(api.server(t).URL, "tok")
	state.load()
	tester := frames(newTester(state.view, 1440, 900))
	if err := tester.Click("Main Agent"); err != nil {
		t.Fatalf("click Main Agent: %v", err)
	}
	tester = frames(tester)
	if created, _ := api.snapshot(); len(created) != 0 {
		t.Fatalf("opening the entry must not create a conversation, posts %v", created)
	}
	chat := state.active()
	if chat == nil {
		t.Fatal("the empty draft has no chat to type into")
	}
	if !state.draftConversation || state.activeID != draftConversationID {
		t.Fatalf("the empty draft is the active scope, active %q draft %v", state.activeID, state.draftConversation)
	}
	stepUI(func() { chat.draft = "第一个问题" })
	tester = frames(tester)
	if err := tester.Click("发送"); err != nil {
		t.Fatalf("click 发送: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		created, _ := api.snapshot()
		if len(created) > 0 {
			break
		}
		waitForUI()
		time.Sleep(time.Millisecond)
	}
	created, _ := api.snapshot()
	if len(created) != 1 {
		t.Fatalf("the first message creates exactly one conversation, posts %v", created)
	}
	if project, ok := created[0]["projectId"]; ok && project != nil && project != "" {
		t.Fatalf("a new conversation must not be bound to a project, body %v", created[0])
	}
	if text, _ := created[0]["text"].(string); text != "第一个问题" {
		t.Fatalf("the first message travels with the create, body %v", created[0])
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if state.activeID != "" && state.activeID != "g1" && state.activeID != "p1" {
			break
		}
		waitForUI()
		time.Sleep(time.Millisecond)
	}
	if state.activeID == "g1" || state.activeID == "p1" || state.activeID == "" {
		t.Fatalf("the new conversation is selected, active %q", state.activeID)
	}
	tester = frames(tester)
	if !tester.HasText("第一个问题") {
		t.Fatalf("the new conversation is listed, texts %q", tester.Texts())
	}
}

// TestNewContextNeverCreatesAConversation keeps /new meaning what it meant: it
// clears the agent context of the conversation that is open and adds no row.
func TestNewContextNeverCreatesAConversation(t *testing.T) {
	api := newF1API()
	state := newShellState(api.server(t).URL, "tok")
	state.load()
	tester := frames(newTester(state.view, 1440, 900))
	if err := tester.Click("消息"); err != nil {
		t.Fatalf("focus the composer: %v", err)
	}
	tester.Type("/new")
	render(tester)
	deadline := time.Now().Add(3 * time.Second)
	for !tester.HasText("/new") && time.Now().Before(deadline) {
		render(tester)
	}
	if err := tester.Click("/new"); err != nil {
		t.Fatalf("click the /new command: %v", err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		created, _ := api.snapshot()
		if len(created) > 0 {
			t.Fatalf("the /new command created a conversation: %v", created)
		}
		waitForUI()
		time.Sleep(10 * time.Millisecond)
	}
}

// TestACreatedConversationSurvivesARestart pins durability: a second shell that
// only reads the daemon list must show the conversation the first shell created,
// selectable like any other thread.
func TestACreatedConversationSurvivesARestart(t *testing.T) {
	api := newF1API()
	first := newShellState(api.server(t).URL, "tok")
	first.load()
	first.startDraftConversation()
	first.sendFromDraft(first.active(), "重启后我还在")
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if id := first.activeID; id != "" && id != "g1" && id != "p1" && id != draftConversationID {
			break
		}
		waitForUI()
		time.Sleep(time.Millisecond)
	}
	created := first.activeID
	if created == "" || created == draftConversationID || created == "g1" || created == "p1" {
		t.Fatalf("the first shell never installed the created conversation, active %q", created)
	}

	restarted := newShellState(api.server(t).URL, "tok")
	restarted.load()
	found := false
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		onUI(nil, func() {})
		stepUI(func() {
			for _, row := range restarted.conversations {
				if row.ID == created {
					found = true
				}
			}
		})
		if found {
			break
		}
		waitForUI()
		time.Sleep(10 * time.Millisecond)
	}
	if !found {
		t.Fatalf("a restarted console does not list the conversation %q, rows %+v", created, restarted.conversations)
	}
	tester := frames(newTester(restarted.view, 1440, 900))
	if !tester.HasText("重启后我还在") {
		t.Fatalf("the conversation keeps its title after a restart, texts %q", tester.Texts())
	}
}
