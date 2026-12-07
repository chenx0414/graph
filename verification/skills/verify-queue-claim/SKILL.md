---
name: verify-queue-claim
description: "Prove the kernel queue never claims one item twice at the same time, never leaves two claimed rows on one node, never leaves a claimed row unrun, and never requeues past MaxStrandedRequeues. A TLA+ model of Graph's ClaimQueued / NodeQueue.Claim / RunNode, checked with TLC. Use when a change touches queue claiming, node dispatch, requeue limits, or the store transaction, or when asked /verify-queue-claim, \"can two runners claim the same item\", \"is the requeue loop bounded\"."
---

# verify-queue-claim

<!-- graph:allow-prose: a skill file is instruction the next agent reads, and the create-formal-verification-skill contract requires it to state the property, the bounds and the sync commit in words. -->

A formal check of one promise: **the queue hands an item to one runner at a time, and
a node never runs two items at once.** A test can only try the interleavings someone
thought to write. This model checks every interleaving inside a stated bound.

## What it covers

| Code | What the model takes from it |
|---|---|
| `backend/internal/graph/core_kernel_queue.go` `ClaimQueued` | one transaction: read the row, raise unless `queued`, write `claimed` |
| `backend/internal/graph/core_kernel_queue.go` `FinishQueued` / `FailQueuedItem` | `claimed` → `done`, or back to `queued` |
| `backend/internal/graph/core_node_queue.go` `NodeQueue.Claim` | a node holding a claimed row takes no more work |
| `backend/internal/graph/core_node_executor.go` `RunNode` | loop `Claim` → run → finish |
| `backend/internal/graph/core_store_executor.go:60` | `BEGIN IMMEDIATE`, which is why the read and the write cannot interleave |
| `backend/internal/graph/core_stranded_delivered.go:3` | `MaxStrandedRequeues = 3`, the requeue bound |

## The properties, and the harm when one breaks

1. **NoConcurrentClaim** — one queue item is never claimed by two claimers at the
   same time. Breaking it runs the same node work twice: a repeated side effect the
   user sees and pays for.
2. **OneClaimedPerNode** — a node never has two claimed rows at once. Breaking it
   interleaves two turns of one agent and corrupts its transcript.
3. **ClaimHeld** — a claimed row is always held by a claimer. Breaking it leaves a
   row claimed with nobody running it: the node stalls until a recovery pass.
4. **NoRequeueBeyondLimit** — an item is requeued at most `MaxRequeues` times.
   Breaking it is the loop that retried one turn forever.

## Run it

```sh
verification/formal/queue-claim/check.sh
```

Exit `0` the promise holds, `1` TLC found a violation (its output names the invariant
and the state sequence that broke it), `3` the tools are missing. Takes about 1s.

First run on a machine without the tools:

```sh
verification/formal/queue-claim/install.sh   # fetches tla2tools.jar into verification/formal/.tools/
```

`install.sh` needs a JDK 11 or newer on `PATH`. It checks for `java` and stops with a
clear message instead of downloading a JDK. The tools are the upstream TLA+ release
`tla2tools.jar` v1.8.0 (single jar, no other dependency).

Read a violation with `/statechart`: it shows the invariant break as its shortest path
in plain words. Do not copy its commands here; they change between releases.

## Bounds and assumptions

- `Nodes = 2`, `ItemsPerNode = 2`, `Claimers = 2`, `MaxRequeues = 2`. Raising any of
  them widens the search and does not change the properties, which are universally
  quantified over the constants. `MaxRequeues = 2` is below the code's
  `MaxStrandedRequeues = 3`; the bound in the model is a constant, so the property is
  about the guard, not about the number.
- The database is assumed to give `BEGIN IMMEDIATE` real mutual exclusion, which is
  what `PRAGMA busy_timeout=5000` and WAL buy in `core_store.go:54`. The model checks
  the code's use of the transaction, not SQLite's own lock implementation.
- One claimer holds one node at a time, matching one goroutine per node in
  `core_graph_runner.go:144`.
- Crash recovery between a claim and a finish is **not** modelled. `ClaimHeld` assumes
  the process that claimed the row either finishes or releases it.

## What it does not cover

- The message-level requeue path `RequeueStrandedDelivered` (it reads the `messages`
  table, not `kernel_queue`). Its bound is `MaxStrandedRequeues` too, but the model
  only covers the queue rows.
- `busy_timeout` retry and the store's own connection pooling.
- Anything about what the claimed work does. The model stops at claim/finish.
- `KernelStore.BlockQueued`, `SetNodeQueuePaused` and the paused-node paths. A paused
  node takes no work in `NodeQueue.Claim`, and the model has no paused state.

## When the check fails

Ask which of two things happened, before touching the model:

- **The verification drifted.** The code changed shape: a step that was one action is
  now two, a guard moved, a new path reaches the claim. Update the model so it again
  describes the code, then rerun. Say what changed.
- **The code is wrong.** Every step of the counterexample can happen in the code. Do
  not weaken the property. Report the counterexample as steps in the code's words,
  name the commit that introduced it, and state the harm in one sentence.

Then follow `/maintain-formal-verification-skill` for the upkeep loop.

## Coverage record

- **Covered at commit:** `1597e17d7b58bf9ae5ae5831687265967a63739d`
- **Covered files:** `core_kernel_queue.go`, `core_node_queue.go`,
  `core_node_executor.go`, `core_store_executor.go`, `core_stranded_delivered.go`
- **Recheck trigger:** any change to those files, to `MaxStrandedRequeues`, or to the
  `kernel_queue` state values. Move the sync commit forward only after confirming the
  model still describes the code at the new commit.
- **Last maintained:** 2026-12-07, from `5a1b5bec` to `1597e17d`. The only commit in
  that range touched this skill file; all nine code files that matter (the five covered
  ones plus the four others that write `kernel_queue`) were unchanged. Re-checked
  against the code, not assumed: every covered function is still in its own file at the
  line the model points to — `ClaimQueued` keeps the `invalid_queue` guard between its
  read and its `UPDATE ... state='claimed'` inside one `Store.Transaction`,
  `NodeQueue.Claim` still refuses a node holding a claimed row, `BEGIN IMMEDIATE` is
  still at `core_store_executor.go:60`, `MaxStrandedRequeues` is still `3`. No function
  was renamed or moved. Same state counts as every run since `dc5869e1` (31105
  generated, 9072 distinct, depth 25), so this run was in sync, not updated.
- **Last maintained (previous):** 2026-12-06, from `8ad1eb4a` to `5a1b5bec`. The only
  commit in that range touched this skill file, so no covered code moved; the five
  covered files and the four other files that write `kernel_queue` were all unchanged.
  Same state counts as before (31105 generated, 9072 distinct, depth 25), so that run
  was in sync too.
- **Last maintained (earlier):** 2026-12-05, from `dc5869e1` to `8ad1eb4a`. None of the five
  covered files changed in that range, and the model still describes them: `ClaimQueued`
  is still one transaction over read/guard/write, `NodeQueue.Claim` still refuses a node
  that holds a claimed row, `RunNode` still loops `Claim` until nil, `BEGIN IMMEDIATE` is
  still at `core_store_executor.go:60`, and `MaxStrandedRequeues` is still `3` and still
  in `core_stranded_delivered.go`. The check passed unchanged, so that run was in sync
  rather than updated.

## What this has proven so far

At `1597e17d`, the model passes: 31105 states generated, 9072 distinct, complete search,
depth 25 — the same counts as every run since `dc5869e1`, which is what "the code did
not change" looks like from here. Three breaks are caught, each on a mutated copy of
the model, never on the committed one; all three were re-confirmed on 2026-12-06:

| Break | Caught by |
|---|---|
| remove `NodeQueue.Claim`'s busy check (the `\A j ... state[j] = "claimed"` guard) | `NoConcurrentClaim` violated |
| remove the requeue limit in `Release` (`requeues[i] < MaxRequeues`) | `NoRequeueBeyondLimit` violated |
| a finished row staying `claimed` (as if `FinishQueued` wrote nothing) | `ClaimHeld` violated |

`NoClaimBeyondLimit` is **not** an independent property: `claims` is typed
`[Items -> 0..MaxClaims]`, so the invariant is true of every state the model can
reach, and no mutation of the transitions can break it. It stays as a type check on
the counter, and it is not evidence that the code bounds its claims. The
`claimed`/`done` rows that `RetryQueueItem` (`core_kernel_graph_control.go:19`) and
`BlockQueued` (`core_kernel_executions.go:133`) put back to `queued` with no bound are
still **not modelled** — see below.

## What it does not cover, precisely

- **`RetryQueueItem`** (`core_kernel_graph_control.go:19`) sets `state='queued'` and
  `generation=generation+1` for a row in any state, with no guard and no counter. It is
  reached from `core_graph_service_control.go:184`. If a turn can be retried from the
  UI without bound, that path has no limit; the model's `Release` does not describe it.
- **`BlockQueued`** (`core_kernel_executions.go:133`) puts a `claimed` row back to
  `queued`; the model has no blocked state.
- **`core_kernel_recovery.go:65`** sets any `claimed` row of a node to a failed state
  in one statement, and pauses that node's queue.
- `RequeueStrandedDelivered` on the `messages` table, `busy_timeout` retry, connection
  pooling, crash recovery between claim and finish, and paused nodes.
