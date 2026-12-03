// graph:table-writes-exempt: a test seeds the invocation rows it then reads
package graph

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

type recordingQueries struct {
	sqlh
	queries []string
	args    [][]any
}

func (r *recordingQueries) Query(query string, args ...any) (*sql.Rows, error) {
	r.queries = append(r.queries, query)
	r.args = append(r.args, args)
	return r.sqlh.Query(query, args...)
}

func (r *recordingQueries) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	r.queries = append(r.queries, query)
	r.args = append(r.args, args)
	return r.sqlh.QueryContext(ctx, query, args...)
}

func TestTheDurationReadOnlyLooksAtThePageItServes(t *testing.T) {
	store := openTaskStore(t, filepath.Join(t.TempDir(), "tasks.sqlite"))
	kernelExec(store.DB, "INSERT INTO projects(id,root,grants) VALUES('p','/tmp/graph-duration-scope','[]')")
	seedAnsweredRound(t, store, "conv", "op-page")

	recorder := &recordingQueries{sqlh: store.Db}
	store.Db = recorder
	store.DB = recorder

	limit := 50
	messages := ListMessages(store, "conv", MessageQuery{Limit: &limit})
	if len(messages) != 1 || messages[0].DurationMs != 9_500 {
		t.Fatalf("the page still reports its duration, got %+v", messages)
	}

	found := false
	for index, query := range recorder.queries {
		if !strings.Contains(query, "MAX(i.settled_at)") {
			continue
		}
		found = true
		if strings.Contains(query, "conversation_id") {
			t.Fatalf("the duration read still scans the whole conversation: %s", query)
		}
		if len(recorder.args[index]) != 1 || recorder.args[index][0] != "op-page" {
			t.Fatalf("the duration read must be given the page's operations, got %v", recorder.args[index])
		}
	}
	if !found {
		t.Fatalf("the page's durations were never read")
	}
}
