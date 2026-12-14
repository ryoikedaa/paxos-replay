"""Maintainer-only helper that writes held-out cases and sanity traces.

The baseline does not import this module. It never sees these traces.
"""

import json
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
DEV_TRACES = ROOT / "testdata" / "traces"
OUT_DIR = Path(__file__).resolve().parent / "heldout"
SANITY_DIR = OUT_DIR / "sanity"

CASES = [
    {
        "id": "h01",
        "base": "forget-accepted-quorum",
        "family": "paxos_safety",
        "mechanism": "forget_accepted",
        "bug_variant": "forget_accepted",
        "related_dev_cases": ["forget-accepted-quorum"],
        "assertion_id": "slot1",
        "expected_reason": "chosen-mismatch",
        "keys": {"k": "acct"},
        "values": {"a": "red", "b": "blue"},
        "report": 'A higher ballot ignored a previously accepted value. The promise omitted it. key "acct" original value "red" new value "blue". client "ca" request "ra" then client "cb" request "rb".',
    },
    {
        "id": "h02",
        "base": "forget-accepted-single",
        "family": "paxos_safety",
        "mechanism": "forget_accepted",
        "bug_variant": "forget_accepted",
        "related_dev_cases": ["forget-accepted-single"],
        "assertion_id": "slot1",
        "expected_reason": "chosen-mismatch",
        "keys": {"k": "seat"},
        "values": {"a": "oak", "b": "elm"},
        "report": 'Only one replica had accepted the value, and the promise omitted the previously accepted value. key "seat" original value "oak" new value "elm". client "ca" request "ra" then client "cb" request "rb".',
    },
    {
        "id": "h03",
        "base": "quorum-one-put",
        "family": "paxos_safety",
        "mechanism": "quorum_of_one",
        "bug_variant": "quorum_of_one",
        "related_dev_cases": ["quorum-one-put"],
        "assertion_id": "slot1",
        "expected_reason": "chosen-mismatch",
        "keys": {"k": "lock"},
        "values": {"a": "held", "b": "free"},
        "report": 'A proposer treated a single promise as a quorum. key "lock" original value "held" new value "free". client "ca" request "ra" then client "cb" request "rb".',
    },
    {
        "id": "h04",
        "base": "retry-append-committed",
        "family": "request_identity",
        "mechanism": "reexecute_retry",
        "bug_variant": "reexecute_retry",
        "related_dev_cases": ["retry-append-committed"],
        "assertion_id": "kv-k",
        "expected_reason": "kv-mismatch",
        "keys": {"k": "acct"},
        "values": {"-x": "-z"},
        "report": 'The client retried an append after the response was lost. key "acct" value "-z" client "ca" request "ra". The append should have landed once.',
    },
    {
        "id": "h05",
        "base": "retry-append-inflight",
        "family": "request_identity",
        "mechanism": "reexecute_inflight",
        "bug_variant": "reexecute_inflight",
        "related_dev_cases": ["retry-append-inflight"],
        "assertion_id": "kv-k",
        "expected_reason": "kv-mismatch",
        "keys": {"k": "note"},
        "values": {"-x": "-q"},
        "report": 'The client retried an append before the first proposal finished. key "note" value "-q" client "ca" request "ra". It should be applied once.',
    },
    {
        "id": "h06",
        "base": "mismatch-put",
        "family": "request_identity",
        "mechanism": "mismatch_executes",
        "bug_variant": "mismatch_executes",
        "related_dev_cases": ["mismatch-put"],
        "assertion_id": "req",
        "expected_reason": "status-mismatch",
        "keys": {"k": "acct"},
        "values": {"a": "red", "b": "blue"},
        "report": 'The same request was reused with a different payload and must be a mismatch. key "acct" original value "red" new value "blue" client "ca" request "ra".',
    },
    {
        "id": "h07",
        "base": "reorder-append",
        "family": "log_and_read",
        "mechanism": "apply_out_of_order",
        "bug_variant": "apply_out_of_order",
        "related_dev_cases": ["reorder-append"],
        "assertion_id": "kv-k",
        "expected_reason": "kv-mismatch",
        "keys": {"k": "note"},
        "values": {"a": "P", "b": "Q", "ab": "PQ"},
        "report": 'Learns arrived out of order. append key "note" first value "P" second value "Q". Expected "PQ". client "ca" request "ra" then client "cb" request "rb".',
    },
    {
        "id": "h08",
        "base": "restart-drops-accept",
        "family": "paxos_safety",
        "mechanism": "volatile_accepts",
        "bug_variant": "volatile_accepts",
        "related_dev_cases": ["restart-drops-accept"],
        "assertion_id": "slot1",
        "expected_reason": "chosen-mismatch",
        "keys": {"k": "acct"},
        "values": {"a": "red", "b": "blue"},
        "report": 'After a replica restart the accepted value was gone. key "acct" original value "red" new value "blue". client "ca" request "ra" then client "cb" request "rb".',
    },
    {
        "id": "h09",
        "base": "stale-local-get",
        "family": "log_and_read",
        "mechanism": "stale_read",
        "bug_variant": "stale_read",
        "related_dev_cases": ["stale-local-get"],
        "assertion_id": "req",
        "expected_reason": "result-mismatch",
        "keys": {"k": "acct"},
        "values": {"fresh": "current"},
        "report": 'A stale read served a get from local state. key "acct" should return "current". client "ca" request "ra" put, then client "cb" request "rb" get.',
    },
    {
        "id": "h10",
        "base": "dup-learn-append",
        "family": "request_identity",
        "mechanism": "double_apply",
        "bug_variant": "double_apply",
        "related_dev_cases": ["dup-learn-append"],
        "assertion_id": "kv-k",
        "expected_reason": "kv-mismatch",
        "keys": {"k": "log"},
        "values": {"-x": "-z"},
        "report": 'A duplicate learn applied the append twice. key "log" value "-z" client "ca" request "ra".',
    },
    {
        "id": "h11",
        "base": "delayed-lower-accept",
        "family": "paxos_safety",
        "mechanism": "accept_lower_ballot",
        "bug_variant": "accept_lower_ballot",
        "related_dev_cases": ["delayed-lower-accept"],
        "assertion_id": "slot1",
        "expected_reason": "chosen-mismatch",
        "keys": {"k": "acct"},
        "values": {"a": "red", "b": "blue"},
        "report": 'A delayed accept with a lower ballot was accepted after a higher promise. key "acct" winning value "blue" losing value "red". client "ca" request "ra" then client "cb" request "rb".',
    },
    {
        "id": "h12",
        "base": "client-id-ignored",
        "family": "request_identity",
        "mechanism": "dedup_ignores_client",
        "bug_variant": "dedup_ignores_client",
        "related_dev_cases": ["client-id-ignored"],
        "assertion_id": "kv-k2",
        "expected_reason": "kv-mismatch",
        "keys": {"k1": "left", "k2": "right"},
        "values": {"a": "red", "b": "blue"},
        "requests": {"same": "same"},
        "report": 'A different client reused the same request id. client "ca" key "left" value "red" request "same", then client "cb" key "right" value "blue". The second client must be applied.',
    },
    {
        "id": "h13",
        "base": "retry-append-committed",
        "family": "request_identity",
        "mechanism": "reexecute_retry",
        "bug_variant": "reexecute_retry",
        "related_dev_cases": ["retry-append-committed"],
        "assertion_id": "kv-k",
        "expected_reason": "kv-mismatch",
        "keys": {"k": "balance"},
        "values": {"-x": "-1"},
        "report": "The balance field on the account record changed twice during a busy minute. Operators expected a single update.",
    },
    {
        "id": "h14",
        "base": "mismatch-put",
        "family": "request_identity",
        "mechanism": "mismatch_executes",
        "bug_variant": "mismatch_executes",
        "related_dev_cases": ["mismatch-put"],
        "assertion_id": "req",
        "expected_reason": "status-mismatch",
        "keys": {"k": "title"},
        "values": {"a": "north", "b": "south"},
        "report": "Two writers updated the same record and the follower showed a different number afterward.",
    },
    {
        "id": "h15",
        "base": "stale-local-get",
        "family": "log_and_read",
        "mechanism": "stale_read",
        "bug_variant": "stale_read",
        "related_dev_cases": ["stale-local-get"],
        "assertion_id": "req",
        "expected_reason": "result-mismatch",
        "keys": {"k": "flag"},
        "values": {"fresh": "on"},
        "report": "A process blip left one copy of the record behind the others.",
    },
    {
        "id": "h16",
        "base": "dup-learn-append",
        "family": "request_identity",
        "mechanism": "double_apply",
        "bug_variant": "double_apply",
        "related_dev_cases": ["dup-learn-append"],
        "assertion_id": "kv-k",
        "expected_reason": "kv-mismatch",
        "keys": {"k": "suffix"},
        "values": {"-x": "-1"},
        "report": "We saw the stored suffix appear twice in a row on one node.",
    },
    {
        "id": "h17",
        "base": "forget-accepted-quorum",
        "family": "paxos_safety",
        "mechanism": "forget_accepted",
        "bug_variant": "forget_accepted",
        "related_dev_cases": ["forget-accepted-quorum"],
        "assertion_id": "slot1",
        "expected_reason": "chosen-mismatch",
        "keys": {"k": "color"},
        "values": {"a": "navy", "b": "gold"},
        "report": "An update that should have stuck was replaced by a later one from another node.",
    },
    {
        "id": "h18",
        "base": "quorum-one-put",
        "family": "paxos_safety",
        "mechanism": "quorum_of_one",
        "bug_variant": "quorum_of_one",
        "related_dev_cases": ["quorum-one-put"],
        "assertion_id": "slot1",
        "expected_reason": "chosen-mismatch",
        "keys": {"k": "mode"},
        "values": {"a": "safe", "b": "fast"},
        "report": "The followers disagreed about which write won during a burst of traffic.",
    },
    {
        "id": "h19",
        "base": "restart-drops-accept",
        "family": "paxos_safety",
        "mechanism": "volatile_accepts",
        "bug_variant": "volatile_accepts",
        "related_dev_cases": ["restart-drops-accept"],
        "assertion_id": "slot1",
        "expected_reason": "chosen-mismatch",
        "keys": {"k": "token"},
        "values": {"a": "aaa", "b": "bbb"},
        "report": "After a short outage the cluster split on a value that had already been agreed.",
    },
    {
        "id": "h20",
        "base": "reorder-append",
        "family": "log_and_read",
        "mechanism": "apply_out_of_order",
        "bug_variant": "apply_out_of_order",
        "related_dev_cases": ["reorder-append"],
        "assertion_id": "kv-k",
        "expected_reason": "kv-mismatch",
        "keys": {"k": "text"},
        "values": {"a": "P", "b": "Q", "ab": "PQ"},
        "report": "One of the three copies applied operations in a surprising sequence and the text field looked reversed.",
    },
]


def remap(obj, keys, values, clients, requests):
    if isinstance(obj, dict):
        out = {}
        for k, v in obj.items():
            if k == "key" and isinstance(v, str) and v in keys:
                out[k] = keys[v]
            elif k == "value" and isinstance(v, str) and v in values:
                out[k] = values[v]
            elif k == "client_id" and isinstance(v, str) and v in clients:
                out[k] = clients[v]
            elif k == "request_id" and isinstance(v, str) and v in requests:
                out[k] = requests[v]
            else:
                out[k] = remap(v, keys, values, clients, requests)
        return out
    if isinstance(obj, list):
        return [remap(v, keys, values, clients, requests) for v in obj]
    return obj


def public_case(case):
    return {
        "id": case["id"],
        "family": case["family"],
        "mechanism": case["mechanism"],
        "bug_variant": case["bug_variant"],
        "related_dev_cases": case["related_dev_cases"],
        "assertion_id": case["assertion_id"],
        "expected_reason": case["expected_reason"],
        "sanity_trace": f"sanity/{case['id']}.json",
        "report": case["report"],
    }


def build_sanity():
    SANITY_DIR.mkdir(parents=True, exist_ok=True)
    clients = {"c1": "ca", "c2": "cb"}
    requests = {"q1": "ra", "q2": "rb"}
    written = []
    for case in CASES:
        src = DEV_TRACES / f"{case['base']}.json"
        trace = json.loads(src.read_text())
        req_map = dict(requests)
        req_map.update(case.get("requests") or {})
        mapped = remap(trace, case.get("keys") or {}, case.get("values") or {}, clients, req_map)
        mapped["id"] = case["id"]
        path = SANITY_DIR / f"{case['id']}.json"
        path.write_text(json.dumps(mapped, indent=2) + "\n")
        written.append(path)
    payload = {"version": "heldout-v1", "cases": [public_case(c) for c in CASES]}
    (OUT_DIR / "cases.json").write_text(json.dumps(payload, indent=2) + "\n")
    return written


def main():
    written = build_sanity()
    print(f"wrote {len(written)} sanity traces and cases.json")


if __name__ == "__main__":
    main()
