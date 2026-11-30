package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type projectCreateAPI struct {
	mu    sync.Mutex
	posts []string
	reply int
	body  string
}

func (a *projectCreateAPI) server(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/projects":
			payload := make([]byte, 4096)
			read, _ := r.Body.Read(payload)
			a.mu.Lock()
			a.posts = append(a.posts, strings.TrimSpace(string(payload[:read])))
			code, body := a.reply, a.body
			a.mu.Unlock()
			if code == 0 {
				code = http.StatusOK
			}
			if body == "" {
				body = `{"projectId":"new-project"}`
			}
			w.WriteHeader(code)
			_, _ = w.Write([]byte(body))
		case r.URL.Path == "/api/conversations":
			_, _ = w.Write([]byte(`[{"id":"g1","title":"Main","role":"global","archivedAt":null}]`))
		case strings.HasPrefix(r.URL.Path, "/api/conversations/g1"):
			_, _ = w.Write([]byte(`{"messages":[{"id":"m1","seq":1,"role":"assistant","text":"你好"}]}`))
		case r.URL.Path == "/api/settings":
			_, _ = w.Write([]byte(`{"projects":[{"id":"13-Graph","archivedAt":null}],"defaultModel":"m1"}`))
		case r.URL.Path == "/api/startup":
			_, _ = w.Write([]byte(`{"mode":"execute","modelCount":1,"source":{"branch":"main","commit":"abc"},"effectiveRev":3}`))
		case r.URL.Path == "/api/config":
			_, _ = w.Write([]byte(`{"revision":3}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func (a *projectCreateAPI) posted() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.posts...)
}

func TestTheSettingsPageOffersACreateProjectEntry(t *testing.T) {
	api := &projectCreateAPI{}
	state := newShellState(api.server(t).URL, "tok")
	state.load()
	state.openModule("settings")
	tester := frames(newTester(state.view, 1440, 900))
	if !tester.HasText("新建项目") {
		t.Fatalf("the settings page offers 新建项目, texts %q", tester.Texts())
	}
}

func TestCreateProjectNeedsAPathBeforeItPosts(t *testing.T) {
	api := &projectCreateAPI{}
	state := newShellState(api.server(t).URL, "tok")
	state.load()
	state.openModule("settings")
	tester := frames(newTester(state.view, 1440, 900))
	if err := tester.Click("新建项目…"); err != nil {
		t.Fatalf("open the create form: %v", err)
	}
	tester = frames(tester)
	if !tester.HasText("目录") {
		t.Fatalf("the form asks for a directory, texts %q", tester.Texts())
	}
	if err := tester.Click("创建"); err != nil {
		t.Fatalf("submit an empty path: %v", err)
	}
	tester = frames(tester)
	if posts := api.posted(); len(posts) != 0 {
		t.Fatalf("an empty path posts nothing, posts %v", posts)
	}
	if !tester.HasText("路径") && !tester.HasText("目录") {
		t.Fatalf("an empty path is explained, texts %q", tester.Texts())
	}
}

func TestCreateProjectPostsThePathAndReportsSuccess(t *testing.T) {
	api := &projectCreateAPI{}
	state := newShellState(api.server(t).URL, "tok")
	state.load()
	state.openModule("settings")
	tester := frames(newTester(state.view, 1440, 900))
	if err := tester.Click("新建项目…"); err != nil {
		t.Fatalf("open the create form: %v", err)
	}
	tester = frames(tester)
	stepUI(func() {
		state.settings.createRoot = "/tmp/demo-project"
		state.settings.createName = "demo-project"
	})
	tester = frames(tester)
	if err := tester.Click("创建"); err != nil {
		t.Fatalf("submit: %v", err)
	}
	deadline := 0
	for len(api.posted()) == 0 && deadline < 200 {
		waitForUI()
		deadline++
	}
	posts := api.posted()
	if len(posts) != 1 {
		t.Fatalf("one post, got %v", posts)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(posts[0]), &body); err != nil {
		t.Fatalf("decode post: %v", err)
	}
	if root, _ := body["root"].(string); root != "/tmp/demo-project" {
		t.Fatalf("the post carries the path, got %v", body)
	}
	if name, _ := body["name"].(string); name != "demo-project" {
		t.Fatalf("the post carries the name, got %v", body)
	}
	tester = frames(tester)
	if !tester.HasText("已创建") {
		t.Fatalf("a created project is reported, texts %q", tester.Texts())
	}
}

func TestCreateProjectShowsTheRefusal(t *testing.T) {
	api := &projectCreateAPI{reply: http.StatusBadRequest, body: `{"code":"invalid_input","message":"That directory is already a project: 13-Graph"}`}
	state := newShellState(api.server(t).URL, "tok")
	state.load()
	state.openModule("settings")
	tester := frames(newTester(state.view, 1440, 900))
	if err := tester.Click("新建项目…"); err != nil {
		t.Fatalf("open the create form: %v", err)
	}
	tester = frames(tester)
	stepUI(func() {
		state.settings.createRoot = "/tmp/existing"
		state.settings.createName = "existing"
	})
	tester = frames(tester)
	if err := tester.Click("创建"); err != nil {
		t.Fatalf("submit: %v", err)
	}
	deadline := 0
	for len(api.posted()) == 0 && deadline < 200 {
		waitForUI()
		deadline++
	}
	tester = frames(tester)
	for attempt := 0; attempt < 50 && !tester.HasText("already a project"); attempt++ {
		waitForUI()
		tester = frames(tester)
	}
	if !tester.HasText("already a project") {
		t.Fatalf("the refusal is shown, texts %q", tester.Texts())
	}
}
