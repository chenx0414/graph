---------------------------- MODULE QueueClaim ----------------------------
(*
  The promise this model checks, in the code's own nouns.

  backend/internal/graph/core_kernel_queue.go

    ClaimQueued(taskID, seq) runs inside Store.Transaction, which issues
    BEGIN IMMEDIATE (core_store_executor.go:60) on the WAL database opened with
    busy_timeout=5000 (core_store.go:54). Inside that transaction it reads the
    row's state, raises invalid_queue unless it is still 'queued', then writes
    'claimed'. The read and the write cannot interleave with another
    transaction; that is the whole reason the code wraps them.

  backend/internal/graph/core_node_queue.go

    NodeQueue.Claim(nodeId) answers nil when the node already holds a claimed
    row, then reads the next queued row and claims it. So one node runs one item
    at a time.

  backend/internal/graph/core_node_executor.go

    RunNode loops Claim -> runOne until Claim answers nil.

  Two claims can be in flight at once: core_graph_runner.go runs one goroutine
  per node (line 144), and nothing stops a second runner or a second process
  from holding the same database open.

  The properties, and the harm when one breaks:

  1. NoConcurrentClaim - one queue item is never claimed by two claimers at the
     same time. Breaking it runs the same node work twice: a repeated side
     effect the user sees and pays for.

  2. OneClaimedPerNode - a node never has two claimed rows at once. Breaking it
     interleaves two turns of one agent, which corrupts its transcript.

  3. ClaimHeld - a claimed row is held by a claimer. Breaking it leaves a row
     claimed with nobody running it: the node stalls until a recovery pass.

  4. NoRequeueBeyondLimit - an item is requeued at most MaxRequeues times, the
     bound core_stranded_delivered.go:3 sets as MaxStrandedRequeues. Breaking it
     is the loop that retried one turn forever.

  What this model does NOT cover: the database engine's own serialisation, the
  busy_timeout retry, crash recovery, and the message-level requeue path
  (RequeueStrandedDelivered) which reads a different table.
*)
EXTENDS Naturals, FiniteSets, TLC

CONSTANTS
  Nodes,          \* how many graph nodes are being run
  ItemsPerNode,   \* how many queue rows each node owns
  Claimers,       \* how many runners compete for rows
  MaxRequeues     \* MaxStrandedRequeues in core_stranded_delivered.go

Items == 1..(Nodes * ItemsPerNode)

\* Item i belongs to node ((i-1) \div ItemsPerNode) + 1, the way a queue row
\* carries node_id beside seq.
nodeOf(i) == ((i - 1) \div ItemsPerNode) + 1

VARIABLES
  state,     \* the state column of kernel_queue
  claims,    \* how many times each item was claimed
  requeues,  \* how many times each item was put back after a failed start
  holder     \* the node each claimer is working on, 0 when idle

vars == <<state, claims, requeues, holder>>

\* claims is bounded by the requeue limit: an item is claimed once, plus once
\* after each time it is requeued.
MaxClaims == MaxRequeues + 1

TypeOK ==
  /\ state \in [Items -> {"queued", "claimed", "done"}]
  /\ claims \in [Items -> 0..MaxClaims]
  /\ requeues \in [Items -> 0..MaxRequeues]
  /\ holder \in [1..Claimers -> 0..Nodes]

\* One BEGIN IMMEDIATE transaction: read the row, refuse it unless it is still
\* queued, write claimed.
ClaimTransaction(c, i) ==
  /\ holder[c] = 0
  /\ state[i] = "queued"
  /\ state' = [state EXCEPT ![i] = "claimed"]
  /\ claims' = [claims EXCEPT ![i] = claims[i] + 1]
  /\ requeues' = requeues
  /\ holder' = [holder EXCEPT ![c] = nodeOf(i)]

\* NodeQueue.Claim: a node holding a claimed row takes no more work, so a
\* claimer picks a queued row of a node nobody holds.
PickItem(c) ==
  \E i \in Items :
    /\ holder[c] = 0
    /\ state[i] = "queued"
    /\ claims[i] < MaxClaims
    /\ \A j \in Items : (nodeOf(j) = nodeOf(i) /\ state[j] = "claimed") => FALSE
    /\ ClaimTransaction(c, i)

\* runOne finished: a claimed row becomes done.
Finish(c) ==
  /\ holder[c] # 0
  /\ \E i \in Items :
       /\ nodeOf(i) = holder[c]
       /\ state[i] = "claimed"
       /\ state' = [state EXCEPT ![i] = "done"]
       /\ claims' = claims
       /\ requeues' = requeues
       /\ holder' = [holder EXCEPT ![c] = 0]

\* The operation could not start, so the row goes back to queued. This is the
\* path MaxStrandedRequeues bounds: past it the item is given up instead.
Release(c) ==
  /\ holder[c] # 0
  /\ \E i \in Items :
       /\ nodeOf(i) = holder[c]
       /\ state[i] = "claimed"
       /\ requeues[i] < MaxRequeues
       /\ state' = [state EXCEPT ![i] = "queued"]
       /\ claims' = claims
       /\ requeues' = [requeues EXCEPT ![i] = requeues[i] + 1]
       /\ holder' = [holder EXCEPT ![c] = 0]

\* Past the limit the item is abandoned rather than retried again.
GiveUp(c) ==
  /\ holder[c] # 0
  /\ \E i \in Items :
       /\ nodeOf(i) = holder[c]
       /\ state[i] = "claimed"
       /\ requeues[i] >= MaxRequeues
       /\ state' = [state EXCEPT ![i] = "done"]
       /\ claims' = claims
       /\ requeues' = requeues
       /\ holder' = [holder EXCEPT ![c] = 0]

Next ==
  \/ \E c \in 1..Claimers : PickItem(c)
  \/ \E c \in 1..Claimers : Finish(c)
  \/ \E c \in 1..Claimers : Release(c)
  \/ \E c \in 1..Claimers : GiveUp(c)

Init ==
  /\ state = [i \in Items |-> "queued"]
  /\ claims = [i \in Items |-> 0]
  /\ requeues = [i \in Items |-> 0]
  /\ holder = [c \in 1..Claimers |-> 0]

Spec == Init /\ [][Next]_vars

-----------------------------------------------------------------------------
(* One queue item is never claimed by two claimers at the same time. *)
NoConcurrentClaim ==
  \A i \in Items :
    \A c1, c2 \in 1..Claimers :
      (c1 # c2 /\ holder[c1] = nodeOf(i) /\ holder[c2] = nodeOf(i)) => FALSE

(* A node never has two claimed rows at once. *)
OneClaimedPerNode ==
  \A n \in 1..Nodes :
    Cardinality({i \in Items : nodeOf(i) = n /\ state[i] = "claimed"}) <= 1

(* A claimed row is held by a claimer, so nothing sits claimed and unrun. *)
ClaimHeld ==
  \A i \in Items :
    state[i] = "claimed" => \E c \in 1..Claimers : holder[c] = nodeOf(i)

(* An item is requeued at most MaxRequeues times. *)
NoRequeueBeyondLimit ==
  \A i \in Items : requeues[i] <= MaxRequeues

(* An item is claimed at most MaxClaims times, which is one initial claim plus
   one per requeue. A claim beyond that is a row claimed after it was already
   taken, which the invalid_queue guard refuses. *)
NoClaimBeyondLimit ==
  \A i \in Items : claims[i] <= MaxClaims
=============================================================================
