// graph:table-writes-exempt: a test seeds the questions it reads back
package graph

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

// One legacy answer was stored as the bare word retry instead of JSON. Decoding
// it panicked, so the whole conversation answered 500: the window could not read
// the transcript at all, which also lost the cursor that loads older pages. A
// single unreadable answer must not take the conversation down with it.
func TestAQuestionWithANonJSONAnswerDoesNotFailTheConversation(t *testing.T) {
	store := openTaskStore(t, filepath.Join(t.TempDir(), "tasks.sqlite"))
	kernelExec(store.DB, "INSERT INTO projects(id,root,grants) VALUES('p','/tmp/bad-answer','[]')")
	kernelExec(store.DB, "INSERT INTO tasks(id,project_id,request,created_seq) VALUES('t','p','r',1)")
	kernelExec(store.DB, `INSERT INTO conversations(id,workspace_project_id,anchor_task_id,title,created_seq,created_at,role)
		VALUES('c','p','t','Main',1,0,'global')`)
	kernelExec(store.DB, `INSERT INTO nodes(task_id,id,spec) VALUES('t','master','{}')`)
	kernelExec(store.DB, `INSERT INTO questions(id,task_id,node_id,kind,data,status,owner,asked_at)
		VALUES('q-legacy','t','master','recovery','{"operationId":"op"}','resolved','main',1)`)
	kernelExec(store.DB, `UPDATE questions SET answer='retry' WHERE id='q-legacy'`)
	app := CreateApp(&TaskRuntime{store: store, kernel: NewKernelStore(store)}, AppOptions{})
	request := httptest.NewRequest(http.MethodGet, "/api/conversations/c", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookieName, Value: app.session})
	recorder := httptest.NewRecorder()
	app.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("a legacy non-JSON answer failed the whole conversation: %d %s", recorder.Code, recorder.Body)
	}
	var body map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("read conversation: %v", err)
	}
	if body["id"] != "c" {
		t.Fatalf("the conversation is returned, got %v", body["id"])
	}
	answers, _ := body["questions"].([]any)
	if len(answers) != 1 {
		t.Fatalf("the legacy question stays readable, got %v", body["questions"])
	}
}
