# Trace schema

Version 1 JSON. Unknown fields, unknown event types, and malformed values are rejected. `seq` starts at 1 and increases by 1. Duplicate, gapped, or decreasing sequence numbers are invalid ordering.

The schedule is the `events` array. Expected behavior is only in `expect.assertions`. Assertions are not commands.

## Top level

- `version` (number, required): `1`
- `id` (string, required)
- `bounds.max_steps` (number): scheduler step cap. Default 100000.
- `bounds.max_messages_per_step` (number): cap on messages emitted while handling one event. Default 128.
- `events` (array, required, non-empty)
- `expect.assertions` (array): correct-behavior checks

Cluster size is fixed at three replicas, `r1`, `r2`, `r3`. Quorum is 2 unless a bug variant changes replica behavior.

## Event types

`submit` and `retry` require `client_id`, `request_id`, `leader`, and `op`.

`deliver`, `drop`, and `duplicate` require `select`. `deliver_all` and `drop_all` may include `select` to limit which in-flight messages move. `duplicate` copies a message; set `select.archive` to copy one that was already delivered.

`restart` requires `actor` (a replica id). `timeout` requires `actor` and `slot`.

### Operations

- `put` and `append` require `key`. `value` may be an empty string.
- `get` requires `key` and must not include a value.
- Missing keys read as the empty string.
- Append concatenates onto the current string. Put replaces it.

### Select

Fields: `type`, `from`, `to`, `slot`, `ballot`, `nth`, `archive`. `slot` or `ballot` of 0 means any. `nth` is a zero-based index into the matches, in queue order. Matches are against the in-flight queue unless `archive` is true.

## Assertions

- `single_chosen`: `slot`, `op`, `client_id`, `request_id`. Exactly one chosen command for that slot, equal to the op.
- `kv_equal`: `key`, `value`, optional `replicas`. Each listed replica's map has that value. `value` may be `""`.
- `request_result`: `client_id`, `request_id`, and `status` and/or `value`. Checks the latest client-visible response.
- `execute_count`: `client_id`, `request_id`, `count`. How many times that request appears in each replica's apply history.

## Request identity

The replicated identity is `(client_id, request_id)`. The payload digest is `op`, `key`, and `value`.

- Same identity and same payload: return the original result once it exists. Do not append or put again.
- Same identity and different payload: return status `mismatch` and do not execute the new payload.
- A retry that arrives before the first copy is applied does not open a second slot.
- Different clients may reuse a request id. Those are different requests.

## Scheduler order

1. Events run in increasing `seq`.
2. When one step emits more than one message, destinations are in lexicographic replica id order (`r1`, `r2`, `r3`).
3. Replica ids and map keys are scanned in sorted order wherever order would affect output.
4. Ballots are disjoint: `r1` uses 1, 4, 7, ...; `r2` uses 2, 5, 8, ...; `r3` uses 3, 6, 9, .... Higher number wins. If two accepted ballots in one promise set tie, the earlier promise in delivery order wins. With these ballots, ties do not occur.

No wall clock, no network, and no map iteration that changes results.
