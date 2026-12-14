# paxos-failure-replay

A deterministic, in-process simulator that replays a versioned JSON schedule against three Paxos replicas and checks the resulting key-value log.

```bash
go run ./cmd/replay replay --trace testdata/traces/retry-append-committed.json --variant reference
go run ./cmd/replay replay --trace testdata/traces/retry-append-committed.json --variant reexecute_retry
```

No API key and no network. The first command is the reference replica. The second is the same trace on a replica that re-executes a committed retry. Both commands below were captured from those invocations.

Reference (`reference`), exit 0:

```text
trace: retry-append-committed
variant: reference
result: pass
digest: 40bc4937d56ded355af300cf7a9b3bcdeb8240e3f9124542ce0b5d2be0b49f39
```

Bug (`reexecute_retry`), exit 1:

```text
trace: retry-append-committed
variant: reexecute_retry
result: assertion failed
kv-k: kv-mismatch on r1: got "-x-x", want "-x"
req: result-mismatch: got "-x-x", want "-x"
inv-execute-once: execute-count on r1 for c1/q1: got 2
digest: b4dcac115d76316e2259c7fcc47060811c27fb2cd3996e6322be3d9db5668e2b
```

The client appended `"-x"` and the command committed. The response was lost, so the client retried the same client id, request id, and payload. The reference replica returns the stored result and leaves the key as `"-x"`. The bug variant treats the retry as a new append, writes a second slot, and the key becomes `"-x-x"`.

```mermaid
flowchart LR
  Trace[Trace] --> Scheduler[Scheduler]
  Scheduler --> Replicas[Replicas]
  Replicas --> Assertions[Assertions]
```

The scheduler is the only source of progress. It delivers, drops, duplicates, and restarts exactly what the trace names. Replicas apply the log. Assertions compare that log with the trace's expected behavior.

Go 1.22.2 and Python 3.12.3. CI uses Go 1.22 and Python 3.12.

## What a run is

Three replicas, `r1`, `r2`, and `r3`. Quorum is 2. Ballots are disjoint and stable across restart: `r1` uses 1, 4, 7, …; `r2` uses 2, 5, 8, …; `r3` uses 3, 6, 9, …. A higher number wins. The next ballot for a replica is its index plus one, then plus three, so a restart does not reuse a ballot.

Operations are `put`, `get`, and `append`. A missing key reads as `""`. Append concatenates. Put replaces. A command is applied only when a `learn` arrives, and only for the contiguous prefix of chosen slots. Reads are log operations, not local map lookups.

A request is the pair `(client_id, request_id)`. The payload digest is `op`, key, and value. A retry with the same payload returns the stored result, or does nothing if that request is still in flight. A retry with a different payload returns status `mismatch` and does not execute. The `dedup_ignores_client` variant keys only by request id, so a second client with the same request id and a different payload is rejected.

Restart clears the command queue and the active proposal. Promised ballots, accepted values, chosen slots, the applied prefix, the key-value map, request records, and the history stay. In-flight messages stay in the network. `volatile_accepts` also clears accepted values. `volatile_promises` also clears promised ballots. There is no disk and no clock: restart is an event in the trace.

## Exit codes

| code | meaning |
| ---: | --- |
| 0 | every assertion passed |
| 1 | an assertion or an invariant failed |
| 2 | the trace or the variant is invalid |
| 3 | the step or message bound was hit |
| 4 | a tooling error, including a panic |

Invariants are `inv-single-chosen`, `inv-prefix` (history equals the chosen prefix), and `inv-execute-once`. They run on every variant, including bug variants. A bug that only trips an invariant still exits 1. The regression suite counts a detection only when the named assertion fails for the expected reason.

## Regression suite

`testdata/manifest.json` lists 12 traces. Each trace is run on `reference` and on one bug variant, then repeated. A pair counts when all of the following hold:

- the reference run exits 0
- the bug run exits 1
- the named assertion failed
- the failure reason contains the expected substring
- every repeat of that case has the same non-empty reference digest and the same bug digest

Invalid input, a stall, a tool error, a crash, or a bug run that passes is not a detection. A divergent digest zeroes that case.

```bash
go build -o bin/replay ./cmd/replay
bin/replay suite --manifest testdata/manifest.json --repeat 10 --json results/suite.json
```

Measured on Go 1.22.2 with replay 0.1.0: **120/120** pairs (`pairs_behavioral_and_repeatable` / `pairs_total` in `results/suite.json`). Twelve cases, ten fresh repeats, identical digests within each case. The procedure and the tool versions are in [docs/evaluation.md](docs/evaluation.md).

| case | family | variant | assertion |
| --- | --- | --- | --- |
| forget-accepted-quorum | paxos_safety | forget_accepted | chosen value differs |
| forget-accepted-single | paxos_safety | forget_accepted | chosen value differs |
| quorum-one-put | paxos_safety | quorum_of_one | chosen value differs |
| delayed-lower-accept | paxos_safety | accept_lower_ballot | chosen value differs |
| restart-drops-accept | paxos_safety | volatile_accepts | chosen value differs |
| retry-append-committed | request_identity | reexecute_retry | key was appended twice |
| retry-append-inflight | request_identity | reexecute_inflight | key was appended twice |
| mismatch-put | request_identity | mismatch_executes | status is not mismatch |
| dup-learn-append | request_identity | double_apply | key was appended twice |
| client-id-ignored | request_identity | dedup_ignores_client | second key stayed empty |
| reorder-append | log_and_read | apply_out_of_order | append order changed |
| stale-local-get | log_and_read | stale_read | get returned the local map |

## Held-out check

A separate 20-case set lives under `experiments/heldout/`. The public case file has the report text and the bug variant. The baseline reads only the report string. It does not open the sanity traces.

```bash
python3 -m experiments baseline --json experiments/results/baseline.json --md experiments/results/baseline.md
python3 -m experiments fixture --json experiments/results/fixture.json --md experiments/results/fixture.md
```

Measured with budget 1 and no baseline retry: the baseline received credit on **12/20** cases. The other 8 produced no candidate, because those reports omit the cue the rule looks for. None were invalid, stalls, or wrong failures.

The fixture command scores three stored candidates (`h04`, `h10`, `h12`) and credited **3/3**. That file is a scorer smoke test. It is not model output. `python3 -m experiments live` does not call a model. Live comparison has not been run.

## What makes a replay deterministic

- One thread. Event `seq` must start at 1 and increase by 1. Gaps and duplicates are invalid.
- Messages are queued. Nothing is delivered unless the trace says so.
- When one step emits several messages, destinations are ordered `r1`, `r2`, `r3`.
- Digests hash canonical JSON with sorted slots, keys, requests, and history.
- There is no wall clock, no network, and no map iteration in the digest.

Two fresh runs of the same trace and variant produce the same digest. The suite check above is that measurement.

## Scope

Fixed at three replicas, in process. Stable state is a field on the replica, not a disk. The trace is the only source of timeouts, restarts, and leader changes. There is no reconfiguration and no Byzantine fault. Values are strings. One replica has one active proposal. The command queue is lost on restart. A client response is recorded on the replica that was named as the leader when that command applies. It is not a network message. Dedup is local until the command is applied, so a retry has to contact a replica that has applied it. A mismatch is a client-visible error, not a log entry. A chosen value recorded by the proposer who saw the quorum survives restart even if the learns were dropped. The durability bugs are accepted-but-not-chosen state, and promised ballots in the other variant.

## Where to read

- [`cmd/replay/main.go`](cmd/replay/main.go) — `replay` and `suite` commands and the exit codes
- [`testdata/traces/retry-append-committed.json`](testdata/traces/retry-append-committed.json) — the trace in the quickstart
- [`results/suite.json`](results/suite.json) — the 120-pair report
- [`docs/trace-schema.md`](docs/trace-schema.md) — events, operations, select, and assertions
- [`docs/evaluation.md`](docs/evaluation.md) — how the numbers above were measured
- [`experiments/results/baseline.json`](experiments/results/baseline.json) — the 12/20 baseline report

Tests cover trace rejection, quorum and adoption, request dedup, each of the 12 scenario pairs, the rule that a stall or a wrong assertion is not a detection, and the held-out scorer. They do not cover a real disk, a real network, or a live model.
