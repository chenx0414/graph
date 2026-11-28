// graph:table-writes-exempt: the test seeds the rows it reads back
package graph

import (
	"encoding/json"
	"path/filepath"
	"strconv"
	"testing"
)

// seedContextResetConversation builds the smallest conversation that has really
// spent context: one completed round whose request reported 19327 context tokens.
func seedContextResetConversation(t *testing.T) *TaskStore {
	t.Helper()
	store := openTaskStore(t, filepath.Join(t.TempDir(), "context-reset.sqlite"))
	t.Cleanup(store.Close)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := store.DB.Exec(query, args...); err != nil {
			t.Fatalf("seed %q: %v", query, err)
		}
	}
	exec(`INSERT INTO projects(id,root,grants) VALUES('p1','/tmp/context-reset','[]')`)
	exec(`INSERT INTO tasks(id,project_id,conversation_id,request,requirement_version,latest_proposal,created_seq,phase)
	      VALUES('t1','p1','c1','say hello',1,0,1,'chatting')`)
	exec(`INSERT INTO conversations(id,workspace_project_id,anchor_task_id,title,created_seq,created_at,role)
	      VALUES('c1','p1','t1','Main',1,0,'global')`)
	exec(`INSERT INTO nodes(task_id,id,spec,status,activation_id,instance_id)
	      VALUES('t1','master','{"role":"master","kind":"agent"}','pending','a1','i1')`)
	exec(`INSERT INTO instances(id,task_id,node_id,model) VALUES('i1','t1','master','m1')`)
	exec(`INSERT INTO operations(id,task_id,node_id,generation,spec,state,reserved,worker_active,dispatched_at,settled_at)
	      VALUES('op1','t1','master',1,'{}','succeeded',0,0,1000,9000)`)
	exec(`INSERT INTO messages(id,conversation_id,role,kind,text,state,operation_id,turn,created_at,updated_at)
	      VALUES('u1','c1','user','chat','先把上次的活干完','done','op1',1,1000,1000)`)
	appendRoundInvocation(t, store, "v1", "op1", 19327, 1000, 9000)
	return store
}

// appendRoundInvocation records one settled request whose usage reported occupancy.
func appendRoundInvocation(t *testing.T, store *TaskStore, id, operationId string, contextTokens, dispatched, settled int64) {
	t.Helper()
	usage := `{"input":100,"output":50,"cacheRead":0,"cacheWrite":0,"contextTokens":` +
		strconv.FormatInt(contextTokens, 10) + `,"firstTokenMs":250,"durationMs":1200}`
	if _, err := store.DB.Exec(`INSERT INTO invocations(id,operation_id,instance_id,model,usage,cost,purpose,dispatched_at,settled_at)
	      VALUES(?,?,'i1','deepseek-v4',?,'{"total":0.02}','completion',?,?)`,
		id, operationId, usage, dispatched, settled); err != nil {
		t.Fatalf("seed invocation %s: %v", id, err)
	}
}

// contextWire is the part of the trajectory payload the console reads. The card
// is drawn from these numbers, so the test reads them here too: a value that is
// only right inside the Go struct is not visible to a user.
type contextWire struct {
	Totals struct {
		Context struct {
			LastTokens int64 `json:"lastTokens"`
			PeakTokens int64 `json:"peakTokens"`
			ResetAt    int64 `json:"resetAt"`
		} `json:"context"`
	} `json:"totals"`
}

func contextOf(t *testing.T, trajectory *ConversationTrajectory) contextWire {
	t.Helper()
	payload, err := json.Marshal(trajectory)
	if err != nil {
		t.Fatalf("marshal the trajectory: %v", err)
	}
	var wire contextWire
	if err := json.Unmarshal(payload, &wire); err != nil {
		t.Fatalf("unmarshal the trajectory: %v", err)
	}
	return wire
}

// A new context must drop the occupancy the previous context reported: the card
// cannot keep saying "33.4% 上下文已用" about a context that was just cleared.
func TestNewContextDropsTheOccupancyOfThePreviousContext(t *testing.T) {
	store := seedContextResetConversation(t)
	before := contextOf(t, BuildConversationTrajectory(store, "c1"))
	if before.Totals.Context.LastTokens != 19327 {
		t.Fatalf("the fixture must spend context before the reset, got %+v", before.Totals.Context)
	}

	(&TaskRuntime{store: store}).Conversations().NewContext("c1", "req-new-context")

	after := contextOf(t, BuildConversationTrajectory(store, "c1"))
	if after.Totals.Context.LastTokens != 0 {
		t.Fatalf("no request ran since the reset, so the reported occupancy is zero, got %+v", after.Totals.Context)
	}
	if after.Totals.Context.ResetAt == 0 {
		t.Fatalf("the payload must carry when the context was reset so the card can say so, got %+v", after.Totals.Context)
	}
}

// Once a request runs in the new context, the card shows that request's
// occupancy again — not the old one, and not zero.
func TestTheFirstRequestAfterAResetReportsItsOwnOccupancy(t *testing.T) {
	store := seedContextResetConversation(t)
	(&TaskRuntime{store: store}).Conversations().NewContext("c1", "req-new-context")
	reset := contextOf(t, BuildConversationTrajectory(store, "c1")).Totals.Context.ResetAt
	if reset == 0 {
		t.Fatal("the reset must be recorded before the next request is measured")
	}

	later := reset + 1000
	if _, err := store.DB.Exec(`INSERT INTO operations(id,task_id,node_id,generation,spec,state,reserved,worker_active,dispatched_at,settled_at)
	      VALUES('op2','t1','master',2,'{}','succeeded',0,0,?,?)`, later, later+500); err != nil {
		t.Fatalf("seed the second operation: %v", err)
	}
	appendRoundInvocation(t, store, "v2", "op2", 5000, later, later+500)

	after := contextOf(t, BuildConversationTrajectory(store, "c1"))
	if after.Totals.Context.LastTokens != 5000 {
		t.Fatalf("the new request's occupancy must win, got %+v", after.Totals.Context)
	}
}

// A conversation that never opened a new context must keep reporting the
// occupancy it really has: the reset rule cannot zero everything.
func TestAConversationThatNeverResetKeepsItsOccupancy(t *testing.T) {
	store := seedContextResetConversation(t)
	wire := contextOf(t, BuildConversationTrajectory(store, "c1"))
	if wire.Totals.Context.LastTokens != 19327 {
		t.Fatalf("without a reset the last measured occupancy stands, got %+v", wire.Totals.Context)
	}
	if wire.Totals.Context.ResetAt != 0 {
		t.Fatalf("no reset happened, so no moment to report, got %+v", wire.Totals.Context)
	}
}
