package graph

// graph:table-writes-exempt: a test seeds the events and operations the journal reads

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The journal is the one place that answers "what happened lately across every
// project". Its first promise is that it never invents a row: every entry is an
// event that exists in the store.
func TestTheJournalListsRecentEventsAcrossProjects(t *testing.T) {
	fixture := seedFleetFixture(t)
	fixture.exec(t, `INSERT INTO events(task_id,type,data,timestamp) VALUES('t-proj','operation.dispatched','{"operationId":"op-1"}',9000)`)
	fixture.exec(t, `INSERT INTO events(task_id,type,data,timestamp) VALUES('t-proj','problem.parked','{"kind":"execution_failed","nodeId":"master","summary":"执行问题：execution_failed"}',9100)`)
	fixture.exec(t, `INSERT INTO events(task_id,type,data,timestamp) VALUES('t-global','operation.dispatched','{"operationId":"op-2"}',9200)`)
	view := fixture.journal(t, "")
	if len(view.Entries) < 3 {
		t.Fatalf("the journal lists the recorded events, got %d", len(view.Entries))
	}
	// Newest first: a timeline read top-down has to start with the latest fact.
	if view.Entries[0].At < view.Entries[len(view.Entries)-1].At {
		t.Fatalf("the journal is newest first, got %+v", view.Entries)
	}
	projects := map[string]bool{}
	for _, entry := range view.Entries {
		projects[entry.ProjectID] = true
		if entry.Kind == "" || entry.Type == "" {
			t.Fatalf("an entry names what happened: %+v", entry)
		}
	}
	if !projects["p1"] || !projects["global-workspace"] {
		t.Fatalf("the journal spans projects, got %v", projects)
	}
}

// A big payload must never travel: the journal is a list, not a dump. The
// recorded operation result in this fixture is far larger than anything a
// timeline row can use.
func TestTheJournalTrimsLargeEventPayloads(t *testing.T) {
	fixture := seedFleetFixture(t)
	huge := `{"operationId":"op-big","result":{"output":{"stdout":"` + strings.Repeat("x", 200*1024) + `"}}}`
	fixture.exec(t, `INSERT INTO events(task_id,type,data,timestamp) VALUES('t-proj','operation.result',?,9300)`, huge)
	view := fixture.journal(t, "")
	for _, entry := range view.Entries {
		if entry.Type != "operation.result" {
			continue
		}
		if len(entry.Summary) > 400 {
			t.Fatalf("a journal row keeps its summary short, got %d bytes", len(entry.Summary))
		}
		return
	}
	t.Fatal("the recorded result is listed")
}

// Active operations are the half of the question a timeline cannot answer: what
// is running right now.
func TestTheJournalCountsActiveOperations(t *testing.T) {
	fixture := seedFleetFixture(t)
	// The fixture already dispatches one operation (o-global) and leaves another
	// dispatched without a worker.
	view := fixture.journal(t, "")
	if view.ActiveOperations < 1 {
		t.Fatalf("a dispatched operation is active, got %d", view.ActiveOperations)
	}
	fixture.exec(t, `UPDATE operations SET state='succeeded' WHERE state IN ('dispatched','intent')`)
	settled := fixture.journal(t, "")
	if settled.ActiveOperations != 0 {
		t.Fatalf("settled operations are not active, got %d", settled.ActiveOperations)
	}
}

// Filtering is how a reader narrows a long timeline; it must be a projection of
// the same facts, not a second source.
func TestTheJournalFiltersByProjectAndKind(t *testing.T) {
	fixture := seedFleetFixture(t)
	fixture.exec(t, `INSERT INTO events(task_id,type,data,timestamp) VALUES('t-proj','operation.dispatched','{"operationId":"op-1"}',9000)`)
	fixture.exec(t, `INSERT INTO events(task_id,type,data,timestamp) VALUES('t-global','problem.parked','{"kind":"execution_failed","summary":"x"}',9100)`)

	global := fixture.journal(t, "?projectId=global-workspace")
	if len(global.Entries) == 0 {
		t.Fatal("the filter returns the chosen project")
	}
	for _, entry := range global.Entries {
		if entry.ProjectID != "global-workspace" {
			t.Fatalf("project filter leaks another project: %+v", entry)
		}
	}
	problems := fixture.journal(t, "?kind=problem")
	if len(problems.Entries) == 0 {
		t.Fatal("the kind filter returns problems")
	}
	for _, entry := range problems.Entries {
		if entry.Kind != "problem" {
			t.Fatalf("kind filter leaks another kind: %+v", entry)
		}
	}
}

// The page is read-only. A journal that could be written would be a second way
// to change state.
func TestTheJournalRefusesWrites(t *testing.T) {
	fixture := seedFleetFixture(t)
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		request := httptest.NewRequest(method, "/api/journal", nil)
		request.AddCookie(&http.Cookie{Name: sessionCookieName, Value: fixture.app.session})
		request.Header.Set("Origin", "http://127.0.0.1:57970")
		recorder := httptest.NewRecorder()
		fixture.app.ServeHTTP(recorder, request)
		if recorder.Code == http.StatusOK {
			t.Fatalf("%s /api/journal must not be routed, got %d", method, recorder.Code)
		}
	}
}

func (fixture *fleetFixture) journal(t *testing.T, query string) journalView {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, "/api/journal"+query, nil)
	request.AddCookie(&http.Cookie{Name: sessionCookieName, Value: fixture.app.session})
	recorder := httptest.NewRecorder()
	fixture.app.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET /api/journal%s -> %d %s", query, recorder.Code, recorder.Body.String())
	}
	var view journalView
	if err := json.Unmarshal(recorder.Body.Bytes(), &view); err != nil {
		t.Fatalf("decode journal: %v", err)
	}
	return view
}

// A project column that prints "conversation:<uuid>" tells the reader nothing:
// the id is an internal key, and the same row already knows the conversation's
// title. The name has to be readable for chat threads exactly as it is for
// project threads.
func TestTheJournalNamesConversationProjects(t *testing.T) {
	fixture := seedFleetFixture(t)
	fixture.exec(t, `INSERT INTO projects(id,root,grants) VALUES('conversation:c-chat','/tmp/c-chat','[]')`)
	fixture.exec(t, `INSERT INTO tasks(id,project_id,request,created_seq,phase,conversation_id) VALUES('t-journal-chat','conversation:c-chat','chat',50,'chatting','c-chat')`)
	fixture.exec(t, `INSERT INTO events(task_id,type,data,timestamp) VALUES('t-journal-chat','operation.dispatched','{"operationId":"op-chat"}',9500)`)
	view := fixture.journal(t, "")
	seen := false
	for _, entry := range view.Entries {
		if entry.Type != "operation.dispatched" || entry.TaskID != "t-journal-chat" {
			continue
		}
		seen = true
		if strings.HasPrefix(entry.ProjectName, "conversation:") {
			t.Fatalf("the project column prints an internal id: %q", entry.ProjectName)
		}
		if entry.ProjectName == "" {
			t.Fatal("the project column names something")
		}
	}
	if !seen {
		t.Fatal("the chat thread's event is listed")
	}
}

// One operation produces a dispatch and a result. Those are two facts about one
// thing, and a timeline that prints both twice reads as two operations: the page
// then reports more activity than happened.
func TestTheJournalCollapsesOneOperationToOneRow(t *testing.T) {
	fixture := seedFleetFixture(t)
	fixture.exec(t, `INSERT INTO events(task_id,type,data,timestamp) VALUES('t-proj','operation.dispatched','{"operationId":"op-merge"}',9600)`)
	fixture.exec(t, `INSERT INTO events(task_id,type,data,timestamp) VALUES('t-proj','operation.result','{"operationId":"op-merge","result":{"outcome":"completed"}}',9700)`)
	view := fixture.journal(t, "")
	count := 0
	for _, entry := range view.Entries {
		if strings.Contains(entry.Summary, "op-merge") {
			count++
			if entry.Type != "operation.result" {
				t.Fatalf("the surviving row keeps the latest state, got %q", entry.Type)
			}
			if entry.At != 9700 {
				t.Fatalf("the surviving row is the latest one, got %d", entry.At)
			}
		}
	}
	if count != 1 {
		t.Fatalf("one operation is one row, got %d", count)
	}
}

// An entry with nothing readable in its payload must still say what it was. A
// blank line costs the reader a row and tells them nothing.
func TestTheJournalNeverLeavesASummaryBlank(t *testing.T) {
	fixture := seedFleetFixture(t)
	fixture.exec(t, `INSERT INTO events(task_id,type,data,timestamp) VALUES('t-proj','operation.dispatched','{}',9800)`)
	fixture.exec(t, `INSERT INTO events(task_id,type,data,timestamp) VALUES('t-proj','rsi.change','{}',9810)`)
	fixture.exec(t, `INSERT INTO events(task_id,type,data,timestamp) VALUES('t-proj','conversation.created','{}',9820)`)
	view := fixture.journal(t, "")
	for _, entry := range view.Entries {
		if strings.TrimSpace(entry.Summary) == "" {
			t.Fatalf("a %q entry has no summary: %+v", entry.Type, entry)
		}
	}
}
