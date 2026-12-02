// graph:table-writes-exempt: the test seeds the rows it reads
package graph

import (
	"path/filepath"
	"testing"
)

func TestADeliveredMessageWhoseOperationWasAbandonedIsStranded(t *testing.T) {
	store := strandedFixture(t)
	seedStrandedDelivered(store, "op-abandoned", "abandoned")
	if count := CountStrandedDelivered(store.Db); count != 1 {
		t.Fatalf("an abandoned operation leaves its message stranded, got %d", count)
	}
}

func TestEveryDeadOperationStateIsStranded(t *testing.T) {
	for _, state := range []string{"abandoned", "failed", "interrupted", "unknown"} {
		store := strandedFixture(t)
		seedStrandedDelivered(store, "op-"+state, state)
		if count := CountStrandedDelivered(store.Db); count != 1 {
			t.Errorf("state %q leaves its message stranded, got %d", state, count)
		}
	}
}

func TestALiveOperationIsNotStranded(t *testing.T) {
	for _, state := range []string{"dispatched", "running", "prepared", "intent"} {
		store := strandedFixture(t)
		seedStrandedDelivered(store, "op-"+state, state)
		if count := CountStrandedDelivered(store.Db); count != 0 {
			t.Errorf("state %q is still work in flight, got %d stranded", state, count)
		}
	}
}

func TestAnAnsweredMessageIsNotStranded(t *testing.T) {
	store := strandedFixture(t)
	seedStrandedDelivered(store, "op-succeeded", "succeeded")
	if count := CountStrandedDelivered(store.Db); count != 0 {
		t.Fatalf("an answered turn is not stranded, got %d", count)
	}
}

func strandedFixture(t *testing.T) *TaskStore {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "tasks.sqlite")
	db, err := OpenSQLite(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	store := NewTaskStore(db, path)
	t.Cleanup(func() { store.Close() })
	seedTask(store)
	kernelExec(store.Db, `INSERT OR IGNORE INTO conversations(id, workspace_project_id, anchor_task_id, title, created_seq, created_at, role)
        VALUES('c1','p1','t1','Main',1,0,'global')`)
	return store
}

func seedStrandedDelivered(store *TaskStore, operationId, state string) {
	kernelExec(store.Db, `INSERT INTO operations(id, task_id, node_id, generation, spec, state, reserved, worker_active, waiting_slot, dispatched_at, settled_at)
        VALUES(?,'t1','n1',1,'{}',?,0,0,0,?,NULL)`, operationId, state, 1)
	next := kernelInt(kernelRow(store.Db, "SELECT COALESCE(MAX(seq),0)+1 AS n FROM messages")["n"])
	kernelExec(store.Db, `INSERT INTO messages(id, conversation_id, seq, role, kind, state, operation_id, text, created_at, updated_at)
        VALUES('m-'||?, 'c1', ?, 'user', 'chat', 'delivered', ?, 'hello', 1, 1)`, operationId, next, operationId)
}

func TestAStrandedTurnIsRequeuedToTheQueue(t *testing.T) {
	store := strandedFixture(t)
	seedStrandedDelivered(store, "op-abandoned", "abandoned")
	if requeued := RequeueStrandedDelivered(store, 10); requeued != 1 {
		t.Fatalf("one stranded turn must be requeued, got %d", requeued)
	}
	state := kernelString(kernelRow(store.Db, "SELECT state FROM messages WHERE id='m-op-abandoned'")["state"])
	if state != "pending" {
		t.Fatalf("the requeued message waits to be dispatched again, got state %q", state)
	}
}

func TestRequeueingIsIdempotent(t *testing.T) {
	store := strandedFixture(t)
	seedStrandedDelivered(store, "op-abandoned", "abandoned")
	RequeueStrandedDelivered(store, 10)
	if again := RequeueStrandedDelivered(store, 10); again != 0 {
		t.Fatalf("a second pass requeued %d turns", again)
	}
}

func TestRequeuingIsBounded(t *testing.T) {
	store := strandedFixture(t)
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		seedStrandedDelivered(store, "op-"+id, "abandoned")
	}
	if requeued := RequeueStrandedDelivered(store, 2); requeued != 2 {
		t.Fatalf("the pass must stop at its limit, got %d", requeued)
	}
}

func TestTheHostSweepRequeuesStrandedTurns(t *testing.T) {
	store := strandedFixture(t)
	seedStrandedDelivered(store, "op-abandoned", "abandoned")
	if requeued := RequeueStrandedDelivered(store, strandedRequeueLimit); requeued != 1 {
		t.Fatalf("the sweep limit must leave room for one turn, got %d", requeued)
	}
	state := kernelString(kernelRow(store.Db, "SELECT state FROM messages WHERE id='m-op-abandoned'")["state"])
	if state != "pending" {
		t.Fatalf("the tick leaves the turn waiting, got %q", state)
	}
}

// The measured loop: a requeued turn was dispatched again, failed again, became
// stranded again, and was requeued again — one message carried eight requeue events.
// Nothing recorded how many times a turn had been retried, so there was no reason to
// ever stop.
func TestARequeuedTurnIsNotRequeuedAgainAndAgain(t *testing.T) {
	store := strandedFixture(t)
	seedStrandedDelivered(store, "op-a", "abandoned")
	for round := 1; round <= 4; round++ {
		requeued := RequeueStrandedDelivered(store, 10)
		// The loop the live database showed: the requeued turn is dispatched again,
		// that operation is abandoned too, and the message carries its retry count.
		seedFailedRound(store, "m-op-a", round)
		if round <= MaxStrandedRequeues {
			if requeued != 1 {
				t.Fatalf("round %d must retry the turn, got %d", round, requeued)
			}
			continue
		}
		if requeued != 0 {
			t.Fatalf("round %d is past the retry limit, got %d requeues", round, requeued)
		}
	}
}

// Past the limit the turn ends in a visible terminal state instead of looping
// silently: the message is abandoned and a question asks the reader whether to retry.
func TestATurnPastTheRetryLimitEndsVisibly(t *testing.T) {
	store := strandedFixture(t)
	seedStrandedDelivered(store, "op-b", "abandoned")
	for round := 1; round <= MaxStrandedRequeues; round++ {
		RequeueStrandedDelivered(store, 10)
		seedFailedRound(store, "m-op-b", round)
	}
	RequeueStrandedDelivered(store, 10)
	state := kernelString(kernelRow(store.Db, "SELECT state FROM messages WHERE id='m-op-b'")["state"])
	if state != "abandoned" {
		t.Fatalf("a turn past the limit ends abandoned, got %q", state)
	}
	if row := kernelRow(store.Db, "SELECT id FROM questions WHERE task_id='t1' AND kind='recovery' AND status='open'"); row == nil {
		t.Fatal("a turn that gave up must ask the reader, not fail silently")
	}
}

// Requeueing must not fight work that is running: a message the live operation still
// covers stays where it is.
func TestARequeueDoesNotTouchATurnWithRunningWork(t *testing.T) {
	store := strandedFixture(t)
	seedStrandedDelivered(store, "op-c", "abandoned")
	kernelExec(store.Db, `INSERT INTO operations(id, task_id, node_id, generation, spec, state, reserved, worker_active, waiting_slot, dispatched_at, settled_at)
        VALUES('op-later','t1','n1',2,'{}','dispatched',1,1,0,?,NULL)`, NowMillis())
	if requeued := RequeueStrandedDelivered(store, 10); requeued != 0 {
		t.Fatalf("a turn covered by running work must be left alone, got %d", requeued)
	}
}

// seedFailedRound models one abandoned attempt of a turn that was dispatched again:
// a new operation that also ends abandoned, and the message delivered for it.
func seedFailedRound(store *TaskStore, messageId string, round int) {
	operationId := "op-retry-" + string(rune('0'+round))
	kernelExec(store.Db, `INSERT INTO operations(id, task_id, node_id, generation, spec, state, reserved, worker_active, waiting_slot, dispatched_at, settled_at)
        VALUES(?,'t1','n1',?,'{}','abandoned',0,0,0,?,NULL)`, operationId, round+1, NowMillis())
	kernelExec(store.Db, `UPDATE messages SET state='delivered', operation_id=? WHERE id=?`, operationId, messageId)
}

// Two passes must not amplify each other: the unsettled sweep raises recovery
// questions for unknown operations, and the requeue pass moves messages. A turn that
// already has an open question must not also be requeued, or each pass feeds the other.
func TestTheRequeueAndTheUnsettledSweepDoNotAmplify(t *testing.T) {
	store := strandedFixture(t)
	seedStrandedDelivered(store, "op-d", "unknown")
	kernelExec(store.Db, `INSERT INTO questions(id, task_id, node_id, kind, data, status, owner)
        VALUES('q-d','t1','n1','recovery','{"operationId":"op-d"}','open','user')`)
	if requeued := RequeueStrandedDelivered(store, 10); requeued != 0 {
		t.Fatalf("a turn already asking the reader must not be requeued too, got %d", requeued)
	}
}
