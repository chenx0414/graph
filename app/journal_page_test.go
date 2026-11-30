package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// journalAPI serves the journal endpoint the way the daemon does, and records
// what the console asked for so the filter test can assert the request, not just
// the screen.
type journalAPI struct {
	mu      sync.Mutex
	queries []string
	entries []map[string]any
	active  int
	// gate holds a journal request open so a test can read the screen while the
	// filter is still in flight. Nil means answer immediately.
	gate chan struct{}
}

func newJournalAPI() *journalAPI {
	return &journalAPI{
		entries: []map[string]any{
			{"cursor": 30, "kind": "problem", "type": "problem.parked", "at": 1795922000000,
				"projectId": "18-xhs-to-md", "projectName": "18-xhs-to-md", "taskId": "t1", "nodeId": "master",
				"summary": "执行问题：execution_failed"},
			{"cursor": 20, "kind": "operation", "type": "operation.dispatched", "at": 1795921000000,
				"projectId": "18-xhs-to-md", "projectName": "18-xhs-to-md", "taskId": "t1", "nodeId": "review",
				"summary": "operation 0be0de9d"},
			{"cursor": 10, "kind": "change", "type": "rsi.change", "at": 1795920000000,
				"projectId": "", "projectName": "", "taskId": "", "summary": "console: Show the context peak"},
		},
		active: 2,
	}
}

func (a *journalAPI) server(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/journal":
			a.mu.Lock()
			a.queries = append(a.queries, r.URL.RawQuery)
			entries, active := a.entries, a.active
			gate := a.gate
			a.mu.Unlock()
			if gate != nil {
				<-gate
			}
			payload, _ := json.Marshal(map[string]any{
				"entries": entries, "activeOperations": active,
				"projects": []map[string]any{
					{"id": "18-xhs-to-md", "name": "18-xhs-to-md"},
					{"id": "19-xhs-mini-tools", "name": "19-xhs-mini-tools"},
				},
			})
			_, _ = w.Write(payload)
		case r.URL.Path == "/api/conversations":
			_, _ = w.Write([]byte(`[{"id":"g1","title":"Main","role":"global","archivedAt":null}]`))
		case strings.HasPrefix(r.URL.Path, "/api/conversations/g1"):
			_, _ = w.Write([]byte(`{"messages":[{"id":"m1","seq":1,"role":"assistant","text":"你好"}]}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func (a *journalAPI) asked() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.queries...)
}

// TestTheRailOpensTheJournal is the entry point: a page nobody can reach is not
// a feature. It has to be a rail item like every other module.
func TestTheRailOpensTheJournal(t *testing.T) {
	found := false
	for _, item := range railItems {
		if item.kind == journalPageID {
			found = true
			if item.label != journalPageTitle {
				t.Fatalf("the rail item is labelled %q, want %q", item.label, journalPageTitle)
			}
		}
	}
	if !found {
		t.Fatalf("the rail lists a journal entry, items %+v", railItems)
	}
}

// TestTheJournalPageShowsTheTimeline pins what a reader sees: each fact with the
// project it belongs to, and the count of operations still running.
func TestTheJournalPageShowsTheTimeline(t *testing.T) {
	api := newJournalAPI()
	state := newShellState(api.server(t).URL, "tok")
	state.load()
	state.openModule(journalPageID)
	tester := frames(newTester(state.view, 1440, 900))
	for _, want := range []string{"Agent Journal", "2 个 operation 仍在运行",
		"执行问题：execution_failed", "operation 0be0de9d", "18-xhs-to-md"} {
		if !tester.HasText(want) {
			t.Fatalf("the journal shows %q, texts %q", want, tester.Texts())
		}
	}
	if tester.HasText("没有记录") {
		t.Fatalf("a journal with entries must not claim to be empty, texts %q", tester.Texts())
	}
}

// TestTheJournalPageIsHonestWhenEmpty keeps the empty state from inventing
// activity: with no entries the page says so and shows no operation count claim.
func TestTheJournalPageIsHonestWhenEmpty(t *testing.T) {
	api := newJournalAPI()
	api.entries = []map[string]any{}
	api.active = 0
	state := newShellState(api.server(t).URL, "tok")
	state.load()
	state.openModule(journalPageID)
	tester := frames(newTester(state.view, 1440, 900))
	if !tester.HasText("还没有记录") {
		t.Fatalf("an empty journal says so, texts %q", tester.Texts())
	}
}

// TestTheJournalPageFiltersThroughTheAPINotTheCache pins the filter: choosing a
// kind narrows the request, so the page can never show a filtered view that the
// daemon did not produce.
func TestTheJournalPageFiltersThroughTheAPINotTheCache(t *testing.T) {
	api := newJournalAPI()
	state := newShellState(api.server(t).URL, "tok")
	state.load()
	state.openModule(journalPageID)
	tester := frames(newTester(state.view, 1440, 900))
	if err := tester.Click("只看 " + journalKindLabel("problem")); err != nil {
		t.Fatalf("click the problem filter: %v", err)
	}
	frames(tester)
	asked := api.asked()
	last := asked[len(asked)-1]
	if !strings.Contains(last, "kind=problem") {
		t.Fatalf("the filter is asked of the daemon, queries %v", asked)
	}
}

// TestTheJournalPageOffersNoWriteAction keeps the page read-only in the UI too:
// a button that changes state would make the journal a second way to act.
func TestTheJournalPageOffersNoWriteAction(t *testing.T) {
	for _, forbidden := range []string{"删除", "归档", "确认", "重试", "恢复"} {
		for _, item := range journalPageActions() {
			if strings.Contains(item, forbidden) {
				t.Fatalf("the journal offers %q, which is a write", item)
			}
		}
	}
}

// Switching a filter asks the daemon again, and the answer takes a moment. The
// page must say it is working: a blank panel reads as "there is nothing", which
// is a different and wrong answer.
func TestTheJournalShowsLoadingWhileAFilterIsInFlight(t *testing.T) {
	api := newJournalAPI()
	api.gate = make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(api.gate) }) }
	t.Cleanup(release)
	state := newShellState(api.server(t).URL, "tok")
	state.load()
	state.openModule(journalPageID)
	tester := frames(newTester(state.view, 1440, 900))
	if err := tester.Click("只看 " + journalKindLabel("problem")); err != nil {
		t.Fatalf("click the problem filter: %v", err)
	}
	tester = frames(tester)
	if !tester.HasText("正在读取") {
		release()
		t.Fatalf("an in-flight filter says it is loading, texts %q", tester.Texts())
	}
	release()
	frames(tester)
}

// A filter that legitimately has no rows must say so with the filter named, so a
// reader can tell "nothing matched" from "the page broke".
func TestTheJournalNamesTheEmptyFilter(t *testing.T) {
	api := newJournalAPI()
	api.entries = []map[string]any{}
	state := newShellState(api.server(t).URL, "tok")
	state.load()
	state.openModule(journalPageID)
	tester := frames(newTester(state.view, 1440, 900))
	if err := tester.Click("只看 " + journalKindLabel("problem")); err != nil {
		t.Fatalf("click the problem filter: %v", err)
	}
	tester = frames(tester)
	found := ""
	for _, text := range tester.Texts() {
		if strings.Contains(text, "还没有记录") {
			found = text
		}
	}
	if found == "" {
		t.Fatalf("an empty filter says so, texts %q", tester.Texts())
	}
	if !strings.Contains(found, "问题") {
		t.Fatalf("the empty state names the filter that matched nothing, got %q", found)
	}
}
