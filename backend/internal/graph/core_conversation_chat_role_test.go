package graph

// graph:table-writes-exempt: a test seeds a conversations row to show the role guard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// A conversation the user starts without a project is its own thread: it owns
// no project, it is not a legacy row left over from an older schema, and it has
// to reach the sidebar that lists conversations. Before this, such a create
// stored the schema default 'legacy', which the console does not list, so the
// thread existed in the database and nowhere on screen.
func TestCreatingAConversationWithoutAProjectMakesItAListedChat(t *testing.T) {
	fixture := seedFleetFixture(t)
	recorder := fixture.post(t, "/api/conversations", map[string]any{
		"requestId": "chat-create-1",
		"text":      "第一个问题",
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("POST /api/conversations -> %d %s", recorder.Code, recorder.Body.String())
	}
	var created map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create answer: %v", err)
	}
	id := kernelString(created["conversationId"])
	if id == "" {
		t.Fatalf("the create answer carries no conversationId: %s", recorder.Body.String())
	}
	row := kernelRow(fixture.store.Db, "SELECT role, project_id, title FROM conversations WHERE id=?", id)
	if role := kernelString(row["role"]); role != string(ConversationChat) {
		t.Fatalf("a conversation started without a project is role %q, want %q", role, ConversationChat)
	}
	if project := kernelString(row["project_id"]); project != "" {
		t.Fatalf("that conversation invents a project: %q", project)
	}
	if title := kernelString(row["title"]); title != "第一个问题" {
		t.Fatalf("the first message names the thread, title %q", title)
	}
	listed := fixture.listConversations(t)
	if !conversationIDs(listed)[id] {
		t.Fatalf("the new conversation is missing from GET /api/conversations: %v", conversationIDs(listed))
	}
}

// The fix must not rewrite what the older roles mean: a project thread stays a
// project thread, and rows already stored as legacy stay legacy.
func TestCreatingWithoutAProjectLeavesTheOtherRolesAlone(t *testing.T) {
	fixture := seedFleetFixture(t)
	before := kernelRow(fixture.store.Db, "SELECT role FROM conversations WHERE id='c-chat'")
	if role := kernelString(before["role"]); role != string(ConversationLegacy) {
		t.Fatalf("the fixture's unprojected row starts %q, want legacy", role)
	}
	fixture.post(t, "/api/conversations", map[string]any{"requestId": "chat-create-2", "text": "另一个问题"})
	after := kernelRow(fixture.store.Db, "SELECT role FROM conversations WHERE id='c-chat'")
	if role := kernelString(after["role"]); role != string(ConversationLegacy) {
		t.Fatalf("creating a chat rewrote an existing legacy row to %q", role)
	}
	project := kernelRow(fixture.store.Db, "SELECT role FROM conversations WHERE id='c-proj'")
	if role := kernelString(project["role"]); role != string(ConversationProject) {
		t.Fatalf("creating a chat rewrote the project thread to %q", role)
	}
}

// A project thread still requires a known project, and the empty-message rule
// this change deliberately keeps is unchanged.
func TestCreatingAConversationKeepsItsExistingGuards(t *testing.T) {
	fixture := seedFleetFixture(t)
	empty := fixture.post(t, "/api/conversations", map[string]any{"requestId": "chat-empty"})
	if empty.Code == http.StatusOK || !strings.Contains(empty.Body.String(), "nonempty first message") {
		t.Fatalf("an empty create is still refused: %d %s", empty.Code, empty.Body.String())
	}
	unknown := fixture.post(t, "/api/conversations", map[string]any{
		"requestId": "chat-unknown", "projectId": "nope", "text": "hi",
	})
	if unknown.Code == http.StatusOK {
		t.Fatalf("an unknown project is still refused: %d %s", unknown.Code, unknown.Body.String())
	}
}

// The role check is a schema constraint, so admitting a new role means the
// migrations that rebuild the conversations table have to agree with the
// constant the runtime writes. This walks an old table through the migration
// and asserts the constraint, the indexes and the triggers survive it.
func TestTheConversationRoleConstraintAdmitsChat(t *testing.T) {
	store := openTaskStore(t, filepath.Join(t.TempDir(), "roles.sqlite"))
	t.Cleanup(store.Close)
	var ddl string
	if err := store.DB.QueryRow("SELECT sql FROM sqlite_master WHERE type='table' AND name='conversations'").Scan(&ddl); err != nil {
		t.Fatalf("read the conversations table: %v", err)
	}
	if !strings.Contains(ddl, "'"+string(ConversationChat)+"'") {
		t.Fatalf("the conversations table refuses the %q role it now writes:\n%s", ConversationChat, ddl)
	}
	names := map[string]bool{}
	rows, err := store.DB.Query("SELECT name FROM sqlite_master WHERE tbl_name='conversations' AND type IN ('index','trigger')")
	if err != nil {
		t.Fatalf("read conversations objects: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan object name: %v", err)
		}
		names[name] = true
	}
	for _, want := range []string{"conversations_archived", "conversations_one_global", "conversations_one_project",
		"conversations_role_insert", "conversations_role_update"} {
		if !names[want] {
			t.Fatalf("the rebuilt table lost %s, objects %v", want, names)
		}
	}
	// The rebuilt table keeps the guard that keeps supervisor roles bound to a project.
	_, err = store.DB.Exec(`INSERT INTO conversations(id,project_id,workspace_project_id,anchor_task_id,title,created_seq,created_at,role)
		VALUES('bad','p1','w','t','x',1,1,'global')`)
	if err == nil || !strings.Contains(err.Error(), "Invalid supervisor project binding") {
		t.Fatalf("a global thread bound to a project is still refused, got %v", err)
	}
}

func (fixture *fleetFixture) post(t *testing.T, path string, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	payload, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("encode %s: %v", path, err)
	}
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(string(payload)))
	request.AddCookie(&http.Cookie{Name: sessionCookieName, Value: fixture.app.session})
	// Every write the console makes carries a local origin; the guard refuses one without it.
	request.Header.Set("Origin", "http://127.0.0.1:57970")
	recorder := httptest.NewRecorder()
	fixture.app.ServeHTTP(recorder, request)
	return recorder
}

type listedConversation struct {
	ID        string `json:"id"`
	Role      string `json:"role"`
	ProjectID string `json:"projectId"`
	Title     string `json:"title"`
}

func (fixture *fleetFixture) listConversations(t *testing.T) []listedConversation {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, "/api/conversations", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookieName, Value: fixture.app.session})
	recorder := httptest.NewRecorder()
	fixture.app.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET /api/conversations -> %d %s", recorder.Code, recorder.Body.String())
	}
	var rows []listedConversation
	if err := json.Unmarshal(recorder.Body.Bytes(), &rows); err != nil {
		t.Fatalf("decode conversation list: %v", err)
	}
	return rows
}

func conversationIDs(rows []listedConversation) map[string]bool {
	ids := map[string]bool{}
	for _, row := range rows {
		ids[row.ID] = true
	}
	return ids
}
