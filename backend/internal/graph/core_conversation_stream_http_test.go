package graph

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

// A reader of one conversation must see the reply it is watching arrive. This asks
// the endpoint the window asks: while a turn streams, the body carries its deltas;
// once the turn is over, the body carries none.
func TestTheConversationEndpointCarriesTheStreamWhileTheTurnRuns(t *testing.T) {
	repo := t.TempDir()
	for _, args := range [][]string{{"init", "-b", "main"}, {"commit", "--allow-empty", "-m", "Target baseline"}} {
		if result := Git(repo, args, nil, nil); result.Code != 0 {
			t.Fatalf("git %v: %s", args, result.Stderr)
		}
	}
	runtime := OpenTaskRuntime(GraphServerOptions{
		StateDir: filepath.Join(t.TempDir(), "state"),
		Projects: []ProjectConfig{{Id: "p1", Root: repo}},
		Live:     &TaskRuntimeLive{Entries: func() []ConfiguredModel { return nil }},
	})
	t.Cleanup(runtime.Close)
	runtime.git.PrepareProject("p1", false, false)
	thread := runtime.OpenProjectThread("p1", "open-project")
	app := CreateApp(runtime, AppOptions{})

	source := AppendMessage(runtime.store, MessageInput{
		ConversationID: thread.ConversationID, Role: MessageRoleUser, Kind: "chat", Text: "讲讲这个仓库",
	})
	_ = source
	// The daemon writes the operation the turn runs under, then the deltas the
	// adapter publishes for it.
	task := kernelString(kernelRow(runtime.store.Db,
		"SELECT anchor_task_id AS id FROM conversations WHERE id=?", thread.ConversationID)["id"])
	if task == "" {
		t.Fatalf("the thread has no anchor task")
	}
	// A fresh thread has no node yet; the operation needs one only because a foreign
	// key says so, so the fixture makes the smallest node the schema accepts.
	kernelExec(runtime.store.Db, `INSERT INTO nodes(task_id,id,spec) VALUES(?,?,?)`,
		task, "master", `{"role":"master","action":"supervise"}`)
	kernelExec(runtime.store.Db, `INSERT INTO instances(id,task_id,node_id,model) VALUES(?,?,?,?)`,
		"inst", task, "master", "seed")
	nodeRow := map[string]any{"id": "master"}
	instanceRow := map[string]any{"id": "inst"}
	operationID := newUUID()
	kernelExec(runtime.store.Db, `INSERT INTO operations(id,task_id,node_id,instance_id,generation,spec,state,reserved,worker_active,dispatched_at)
      VALUES(?,?,?,?,?,?,?,?,?,?)`, operationID, task, kernelString(nodeRow["id"]), kernelString(instanceRow["id"]), 1, "{}", "not_sent", 0, 0, NowMillis())
	// The adapter publishes the accumulated text with each delta, which is what makes
	// a reader that missed the last poll still see the whole reply.
	accumulated := ""
	for _, delta := range []string{"第一段。", "第二段。", "第三段。"} {
		accumulated += delta
		PublishConversationDelta(runtime.store, PiAdapterConversationDelta{
			TaskId: task, ConversationId: thread.ConversationID, OperationId: operationID,
			EntryId: "entry-1", PartId: "0", Ordinal: 0, Delta: delta,
			Text: accumulated, Length: runeLen(accumulated),
		})
	}

	read := func() (streams []ConversationStream, messages int) {
		request := httptest.NewRequest(http.MethodGet, "/api/conversations/"+thread.ConversationID, nil)
		request.AddCookie(&http.Cookie{Name: sessionCookieName, Value: app.session})
		recorder := httptest.NewRecorder()
		app.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusOK {
			t.Fatalf("GET conversation -> %d %s", recorder.Code, recorder.Body.String())
		}
		var body struct {
			Streams  []ConversationStream `json:"streams"`
			Messages []map[string]any     `json:"messages"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
			t.Fatalf("the body is not the conversation view: %v", err)
		}
		return body.Streams, len(body.Messages)
	}

	streams, _ := read()
	if len(streams) == 0 {
		t.Fatalf("a turn is streaming and the endpoint answers no streams, so the window can only show the reply once it is complete")
	}
	joined := ""
	for _, stream := range streams {
		joined += stream.Text
	}
	if joined != "第一段。第二段。第三段。" {
		t.Fatalf("the endpoint carries %q, want the deltas in order", joined)
	}

	// The turn ends: the reply is a message now, and the deltas are gone.
	runtime.store.MarkOperationSucceeded(operationID, "{}", nil, NowMillis())
	if streams, _ := read(); len(streams) != 0 {
		t.Fatalf("a finished turn still answers %d stream(s): %+v", len(streams), streams)
	}
}
