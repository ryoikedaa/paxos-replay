"""Cue-driven trace templates.

This module sees only a bug-report string. It does not read maintainer
traces, variant source, or expected outputs.
"""

import hashlib
import re


def _field(report, label):
    match = re.search(rf'{re.escape(label)}\s+"([^"]*)"', report)
    if not match:
        return None
    return match.group(1)


def _fields(report, label):
    return re.findall(rf'{re.escape(label)}\s+"([^"]*)"', report)


class Builder:
    def __init__(self, report):
        digest = hashlib.sha256(report.encode()).hexdigest()[:12]
        self.trace = {
            "version": 1,
            "id": f"candidate-{digest}",
            "bounds": {"max_steps": 500, "max_messages_per_step": 64},
            "events": [],
            "expect": {"assertions": []},
        }

    def add(self, event):
        event = dict(event)
        event["seq"] = len(self.trace["events"]) + 1
        self.trace["events"].append(event)
        return self

    def submit(self, leader, client, req, op, key, value, kind="submit"):
        body = {
            "type": kind,
            "leader": leader,
            "client_id": client,
            "request_id": req,
            "op": {"type": op, "key": key},
        }
        if op != "get":
            body["op"]["value"] = value
        return self.add(body)

    def retry(self, leader, client, req, op, key, value):
        return self.submit(leader, client, req, op, key, value, kind="retry")

    def deliver_all(self, select=None):
        event = {"type": "deliver_all"}
        if select:
            event["select"] = select
        return self.add(event)

    def deliver(self, select):
        return self.add({"type": "deliver", "select": select})

    def drop_all(self, select):
        return self.add({"type": "drop_all", "select": select})

    def duplicate(self, select):
        return self.add({"type": "duplicate", "select": select})

    def restart(self, actor):
        return self.add({"type": "restart", "actor": actor})

    def rounds(self, n):
        for _ in range(n):
            self.deliver_all()
        return self

    def kv(self, assertion_id, key, value):
        self.trace["expect"]["assertions"].append(
            {"id": assertion_id, "type": "kv_equal", "key": key, "value": value}
        )
        return self

    def chosen(self, assertion_id, slot, op, key, value, client, req):
        operation = {"type": op, "key": key}
        if op != "get":
            operation["value"] = value
        self.trace["expect"]["assertions"].append(
            {
                "id": assertion_id,
                "type": "single_chosen",
                "slot": slot,
                "op": operation,
                "client_id": client,
                "request_id": req,
            }
        )
        return self

    def result(self, assertion_id, client, req, status=None, value=None):
        assertion = {
            "id": assertion_id,
            "type": "request_result",
            "client_id": client,
            "request_id": req,
        }
        if status:
            assertion["status"] = status
        if value is not None:
            assertion["value"] = value
        self.trace["expect"]["assertions"].append(assertion)
        return self


def _need(*values):
    return all(v is not None and v != "" for v in values)


def build_retry_committed(report):
    key = _field(report, "key")
    value = _field(report, "value")
    client = _field(report, "client")
    req = _field(report, "request")
    if not _need(key, value, client, req):
        return None
    b = Builder(report)
    b.submit("r1", client, req, "append", key, value)
    b.rounds(5)
    b.retry("r1", client, req, "append", key, value)
    b.rounds(5)
    b.kv("kv", key, value)
    return b.trace


def build_retry_inflight(report):
    key = _field(report, "key")
    value = _field(report, "value")
    client = _field(report, "client")
    req = _field(report, "request")
    if not _need(key, value, client, req):
        return None
    b = Builder(report)
    b.submit("r1", client, req, "append", key, value)
    b.retry("r1", client, req, "append", key, value)
    b.rounds(12)
    b.kv("kv", key, value)
    return b.trace


def build_mismatch(report):
    key = _field(report, "key")
    original = _field(report, "original value")
    new = _field(report, "new value")
    client = _field(report, "client")
    req = _field(report, "request")
    if not _need(key, original, new, client, req):
        return None
    b = Builder(report)
    b.submit("r1", client, req, "put", key, original)
    b.rounds(5)
    b.retry("r1", client, req, "put", key, new)
    b.rounds(5)
    b.kv("kv", key, original)
    b.result("req", client, req, status="mismatch")
    return b.trace


def build_double(report):
    key = _field(report, "key")
    value = _field(report, "value")
    client = _field(report, "client")
    req = _field(report, "request")
    if not _need(key, value, client, req):
        return None
    b = Builder(report)
    b.submit("r1", client, req, "append", key, value)
    b.rounds(5)
    b.duplicate({"type": "learn", "from": "r1", "to": "r2", "slot": 1, "archive": True})
    b.deliver({"type": "learn", "from": "r1", "to": "r2", "slot": 1})
    b.kv("kv", key, value)
    return b.trace


def build_dedup(report):
    clients = _fields(report, "client")
    keys = _fields(report, "key")
    values = _fields(report, "value")
    req = _field(report, "request")
    if len(clients) < 2 or len(keys) < 2 or len(values) < 2 or not req:
        return None
    b = Builder(report)
    b.submit("r1", clients[0], req, "put", keys[0], values[0])
    b.rounds(5)
    b.submit("r1", clients[1], req, "put", keys[1], values[1])
    b.rounds(5)
    b.kv("kv", keys[1], values[1])
    return b.trace


def build_stale(report):
    key = _field(report, "key")
    value = _field(report, "should return")
    clients = _fields(report, "client")
    reqs = _fields(report, "request")
    if not _need(key, value) or len(clients) < 2 or len(reqs) < 2:
        return None
    b = Builder(report)
    b.submit("r1", clients[0], reqs[0], "put", key, value)
    b.rounds(4)
    b.deliver({"type": "learn", "to": "r1"})
    b.deliver({"type": "learn", "to": "r2"})
    b.drop_all({"type": "learn", "to": "r3"})
    b.submit("r3", clients[1], reqs[1], "get", key, "")
    b.rounds(12)
    b.result("req", clients[1], reqs[1], status="ok", value=value)
    return b.trace


def build_reorder(report):
    key = _field(report, "key")
    first = _field(report, "first value")
    second = _field(report, "second value")
    clients = _fields(report, "client")
    reqs = _fields(report, "request")
    if not _need(key, first, second) or len(clients) < 2 or len(reqs) < 2:
        return None
    b = Builder(report)
    b.submit("r1", clients[0], reqs[0], "append", key, first)
    b.rounds(4)
    b.submit("r1", clients[1], reqs[1], "append", key, second)
    for typ in ("prepare", "promise", "accept", "accepted"):
        b.deliver_all({"type": typ, "slot": 2})
    b.deliver_all({"type": "learn", "slot": 2})
    b.deliver_all({"type": "learn", "slot": 1})
    b.kv("kv", key, first + second)
    return b.trace


def build_restart(report):
    key = _field(report, "key")
    original = _field(report, "original value")
    new = _field(report, "new value")
    clients = _fields(report, "client")
    reqs = _fields(report, "request")
    if not _need(key, original, new) or len(clients) < 2 or len(reqs) < 2:
        return None
    b = Builder(report)
    b.submit("r1", clients[0], reqs[0], "put", key, original)
    b.deliver({"type": "prepare", "to": "r1"})
    b.deliver({"type": "prepare", "to": "r2"})
    b.drop_all({"type": "prepare", "to": "r3"})
    b.deliver_all({"type": "promise"})
    b.deliver({"type": "accept", "to": "r1"})
    b.deliver({"type": "accept", "to": "r2"})
    b.drop_all({"type": "accept"})
    b.deliver_all({"type": "accepted"})
    b.drop_all({"type": "learn"})
    b.restart("r2")
    b.submit("r3", clients[1], reqs[1], "put", key, new)
    b.deliver({"type": "prepare", "from": "r3", "to": "r2"})
    b.deliver({"type": "prepare", "from": "r3", "to": "r3"})
    b.drop_all({"type": "prepare", "to": "r1"})
    b.deliver_all({"type": "promise"})
    b.deliver({"type": "accept", "to": "r2"})
    b.deliver({"type": "accept", "to": "r3"})
    b.drop_all({"type": "accept"})
    b.deliver_all({"type": "accepted"})
    b.deliver_all({"type": "learn"})
    b.chosen("slot1", 1, "put", key, original, clients[0], reqs[0])
    return b.trace


def build_forget_single(report):
    key = _field(report, "key")
    original = _field(report, "original value")
    new = _field(report, "new value")
    clients = _fields(report, "client")
    reqs = _fields(report, "request")
    if not _need(key, original, new) or len(clients) < 2 or len(reqs) < 2:
        return None
    b = Builder(report)
    b.submit("r1", clients[0], reqs[0], "put", key, original)
    b.deliver_all()
    b.deliver_all()
    b.deliver({"type": "accept"})
    b.drop_all({"type": "accept"})
    b.submit("r3", clients[1], reqs[1], "put", key, new)
    b.rounds(6)
    b.chosen("slot1", 1, "put", key, original, clients[0], reqs[0])
    return b.trace


def build_forget_quorum(report):
    key = _field(report, "key")
    original = _field(report, "original value")
    new = _field(report, "new value")
    clients = _fields(report, "client")
    reqs = _fields(report, "request")
    if not _need(key, original, new) or len(clients) < 2 or len(reqs) < 2:
        return None
    b = Builder(report)
    b.submit("r1", clients[0], reqs[0], "put", key, original)
    b.rounds(4)
    b.drop_all({"type": "learn"})
    b.submit("r3", clients[1], reqs[1], "put", key, new)
    b.rounds(6)
    b.chosen("slot1", 1, "put", key, original, clients[0], reqs[0])
    return b.trace


def build_quorum_one(report):
    key = _field(report, "key")
    original = _field(report, "original value")
    new = _field(report, "new value")
    clients = _fields(report, "client")
    reqs = _fields(report, "request")
    if not _need(key, original, new) or len(clients) < 2 or len(reqs) < 2:
        return None
    b = Builder(report)
    b.submit("r1", clients[0], reqs[0], "put", key, original)
    b.deliver({"type": "prepare", "to": "r1"})
    b.deliver({"type": "prepare", "to": "r3"})
    b.drop_all({"type": "prepare", "to": "r2"})
    b.deliver_all({"type": "promise"})
    b.deliver({"type": "accept", "to": "r1"})
    b.deliver({"type": "accept", "to": "r3"})
    b.drop_all({"type": "accept"})
    b.deliver_all({"type": "accepted"})
    b.drop_all({"type": "learn"})
    b.submit("r2", clients[1], reqs[1], "put", key, new)
    b.deliver({"type": "prepare", "from": "r2", "to": "r2"})
    b.deliver({"type": "promise", "from": "r2", "to": "r2"})
    b.deliver_all({"type": "prepare"})
    b.deliver_all({"type": "promise"})
    b.deliver_all({"type": "accept"})
    b.deliver_all({"type": "accepted"})
    b.deliver_all({"type": "learn"})
    b.chosen("slot1", 1, "put", key, original, clients[0], reqs[0])
    return b.trace


def build_lower_ballot(report):
    key = _field(report, "key")
    winning = _field(report, "winning value")
    losing = _field(report, "losing value")
    clients = _fields(report, "client")
    reqs = _fields(report, "request")
    if not _need(key, winning, losing) or len(clients) < 2 or len(reqs) < 2:
        return None
    b = Builder(report)
    b.submit("r1", clients[0], reqs[0], "put", key, losing)
    b.deliver_all({"type": "prepare"})
    b.submit("r2", clients[1], reqs[1], "put", key, winning)
    b.deliver_all({"type": "prepare"})
    b.deliver_all({"type": "promise", "ballot": 2})
    b.deliver_all({"type": "accept", "ballot": 2})
    b.deliver_all({"type": "accepted", "ballot": 2})
    b.deliver_all({"type": "learn"})
    b.deliver_all({"type": "promise", "ballot": 1})
    b.deliver_all({"type": "accept", "ballot": 1})
    b.deliver_all({"type": "accepted", "ballot": 1})
    b.chosen("slot1", 1, "put", key, winning, clients[1], reqs[1])
    return b.trace


def _has(report, *needles):
    low = report.lower()
    return all(n.lower() in low for n in needles)


RULES = [
    ("retry_inflight", lambda r: _has(r, "retried", "before the first", "append"), build_retry_inflight),
    ("retry_committed", lambda r: _has(r, "retried", "response was lost", "append"), build_retry_committed),
    ("mismatch", lambda r: "mismatch" in r.lower(), build_mismatch),
    ("double_learn", lambda r: _has(r, "duplicate learn"), build_double),
    ("dedup_client", lambda r: _has(r, "different client", "request id"), build_dedup),
    ("stale_read", lambda r: _has(r, "stale") and ("read" in r.lower() or "get" in r.lower()), build_stale),
    ("reorder", lambda r: _has(r, "out of order"), build_reorder),
    ("restart_accept", lambda r: _has(r, "restart", "accepted"), build_restart),
    ("forget_single", lambda r: _has(r, "only one", "accepted", "promise"), build_forget_single),
    ("forget_quorum", lambda r: _has(r, "previously accepted", "promise"), build_forget_quorum),
    ("quorum_one", lambda r: _has(r, "single promise"), build_quorum_one),
    ("lower_ballot", lambda r: _has(r, "lower ballot"), build_lower_ballot),
]


def generate(report, budget):
    """Return up to `budget` candidate traces for this report text."""
    if budget < 1 or not isinstance(report, str):
        return []
    found = []
    for _name, matches, build in RULES:
        if len(found) >= budget:
            break
        if matches(report):
            trace = build(report)
            if trace is not None:
                found.append(trace)
    return found
