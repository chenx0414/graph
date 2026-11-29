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

// F2 vocabulary. These read the words a user sees, so a test can assert the
// confirmation without reaching into the code that paints it.
const pauseResume = "继续"

// f2API is a conversation the console can pause, with a record of every POST it
// received. Nothing here fakes the pause: the console reads it off the same
// conversation payload the daemon sends, so a passing test also proves the
// rendered notice follows the server's state.
type f2API struct {
	mu     sync.Mutex
	paused bool
	posts  []string
	// gate holds a POST open so a test can read the screen while the request is
	// still in flight. Nil means no hold.
	gate chan struct{}
}

func (a *f2API) sent() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.posts...)
}

func (a *f2API) server(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			payload := make([]byte, 2048)
			read, _ := r.Body.Read(payload)
			a.mu.Lock()
			a.posts = append(a.posts, r.URL.Path+" "+strings.TrimSpace(string(payload[:read])))
			switch {
			case strings.HasSuffix(r.URL.Path, "/pause"):
				a.paused = true
			case strings.HasSuffix(r.URL.Path, "/resume"):
				a.paused = false
			}
			gate := a.gate
			a.mu.Unlock()
			if gate != nil {
				<-gate
			}
			_, _ = w.Write([]byte(`{}`))
			return
		}
		a.mu.Lock()
		paused := a.paused
		a.mu.Unlock()
		switch r.URL.Path {
		case "/api/conversations":
			_, _ = w.Write([]byte(`[{"id":"c1","title":"Main","role":"global","archivedAt":null}]`))
		case "/api/conversations/c1":
			flag := "false"
			if paused {
				flag = "true"
			}
			_, _ = w.Write([]byte(`{"paused":` + flag + `,"messages":[{"id":"m1","seq":1,"role":"assistant","text":"等你决定"}]}`))
		case "/api/conversations/c1/trajectory":
			_, _ = w.Write([]byte(`{"conversationId":"c1","turns":[],"requests":[],"events":[],"totals":{},"agents":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

// f2Shell opens the shell on a conversation whose pause state the daemon
// already reports, and waits until that state is on hand.
func f2Shell(t *testing.T, paused bool) (*shellState, *f2API) {
	t.Helper()
	api := &f2API{paused: paused}
	state := newShellState(api.server(t).URL, "tok")
	state.load()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if active := state.active(); active != nil && !active.loading && len(active.messages) > 0 {
			if active.paused != paused {
				t.Fatalf("the console read paused %v, the daemon reports %v", active.paused, paused)
			}
			return state, api
		}
		waitForUI()
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("the console never read the conversation, paused %v", paused)
	return nil, nil
}

// chatOf returns the conversation the shell opened.
func chatOf(t *testing.T, state *shellState) *chatState {
	t.Helper()
	active := state.active()
	if active == nil {
		t.Fatal("the shell has no active conversation")
	}
	return active
}

// TestTheDefaultWhiteboardShowsThePauseState is the visible confirmation F2
// asked for: the default layout places the context, network and collaboration
// cards and the chat, and a paused conversation has to say so in that layout,
// not only in a panel the default board does not place.
func TestTheDefaultWhiteboardShowsThePauseState(t *testing.T) {
	paused, _ := f2Shell(t, true)
	tester := frames(newTester(paused.view, 1440, 900))
	if !tester.HasText(pauseNoticeText) {
		t.Fatalf("a paused conversation must say so on the default board, texts %q", tester.Texts())
	}
	box, ok := tester.Find(findPauseNotice(tester))
	if !ok {
		t.Fatalf("the pause notice has no box, texts %q", tester.Texts())
	}
	if box.W <= 0 || box.H <= 0 {
		t.Fatalf("the pause notice has no visible area, box %+v", box)
	}

	running, _ := f2Shell(t, false)
	quiet := frames(newTester(running.view, 1440, 900))
	if quiet.HasText(pauseNoticeText) {
		t.Fatalf("a running conversation shows no pause notice, texts %q", quiet.Texts())
	}
	if quiet.HasText(pauseResume) {
		t.Fatalf("a running conversation offers no resume, texts %q", quiet.Texts())
	}
}

// findPauseNotice returns the text of the pause notice the last frame paints.
func findPauseNotice(tester *ui.Tester) string {
	for _, text := range tester.Texts() {
		if strings.Contains(text, pauseNoticeText) {
			return text
		}
	}
	return pauseNoticeText
}

// TestAPausedConversationStaysResumableWhileTheDraftHasText pins the second half
// of F2: typing a prompt must not push the resume entry out of reach, resuming
// must not send what is in the composer, and the draft must survive.
func TestAPausedConversationStaysResumableWhileTheDraftHasText(t *testing.T) {
	state, api := f2Shell(t, true)
	chat := chatOf(t, state)
	stepUI(func() { chat.draft = "继续做" })
	tester := frames(newTester(state.view, 1440, 900))
	if !tester.HasText(pauseNoticeText) {
		t.Fatalf("the pause stays visible with a draft in the composer, texts %q", tester.Texts())
	}
	if !tester.HasText(pauseResume) {
		t.Fatalf("a draft must leave the resume reachable, texts %q", tester.Texts())
	}
	if err := tester.Click(pauseResume); err != nil {
		t.Fatalf("click 继续: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for chat.paused && time.Now().Before(deadline) {
		waitForUI()
		time.Sleep(time.Millisecond)
	}
	if chat.paused {
		t.Fatalf("继续 must resume the round, console paused %v", chat.paused)
	}
	resumed := false
	for _, post := range api.sent() {
		if strings.Contains(post, "/resume") {
			resumed = true
		}
		if strings.Contains(post, "/messages") {
			t.Fatalf("resuming must not send the draft, posts %q", api.sent())
		}
	}
	if !resumed {
		t.Fatalf("继续 must reach the resume route, posts %q", api.sent())
	}
	if chat.draft != "继续做" {
		t.Fatalf("resuming keeps the draft, got %q", chat.draft)
	}
	tester = frames(tester)
	if tester.HasText(pauseNoticeText) {
		t.Fatalf("the notice clears once the round runs again, texts %q", tester.Texts())
	}
}

// TestTheDefaultWhiteboardReportsANewContextInFlight covers the other standing
// status the default board never showed: opening a new agent context said
// nothing until the context card was reopened.
func TestTheDefaultWhiteboardReportsANewContextInFlight(t *testing.T) {
	state, api := f2Shell(t, false)
	chat := chatOf(t, state)
	release := make(chan struct{})
	api.mu.Lock()
	api.gate = release
	api.mu.Unlock()
	t.Cleanup(func() { close(release) })
	tester := frames(newTester(state.view, 1440, 900))
	if tester.HasText(newContextPending) {
		t.Fatalf("nothing is in flight yet, texts %q", tester.Texts())
	}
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
	for len(api.sent()) == 0 && time.Now().Before(deadline) {
		waitForUI()
		time.Sleep(time.Millisecond)
	}
	posts := api.sent()
	found := false
	for _, post := range posts {
		if strings.Contains(post, "/new-context") {
			found = true
		}
	}
	if !found {
		t.Fatalf("the /new command must open a new context, posts %q", posts)
	}
	tester = frames(tester)
	if !tester.HasText(newContextPending) {
		t.Fatalf("a new context in flight must be visible without opening a board panel, texts %q", tester.Texts())
	}
	if chat.draft != "" {
		t.Fatalf("the command clears the draft, got %q", chat.draft)
	}
}
