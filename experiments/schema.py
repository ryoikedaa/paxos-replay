"""Small structural checks before a candidate is given to the simulator."""

KNOWN_EVENTS = {
    "submit",
    "retry",
    "deliver",
    "deliver_all",
    "drop",
    "drop_all",
    "duplicate",
    "restart",
    "timeout",
}
KNOWN_OPS = {"put", "get", "append"}
KNOWN_ASSERTIONS = {"single_chosen", "kv_equal", "request_result", "execute_count"}


def validate_trace(trace):
    errors = []
    if not isinstance(trace, dict):
        return ["trace must be a JSON object"]
    if trace.get("version") != 1:
        errors.append("version must be 1")
    if not isinstance(trace.get("id"), str) or not trace.get("id"):
        errors.append("id is required")
    events = trace.get("events")
    if not isinstance(events, list) or not events:
        errors.append("events must be a non-empty array")
        events = []
    for i, event in enumerate(events):
        if not isinstance(event, dict):
            errors.append(f"event {i} is not an object")
            continue
        if event.get("seq") != i + 1:
            errors.append(f"event {i} has seq {event.get('seq')}, want {i + 1}")
        if event.get("type") not in KNOWN_EVENTS:
            errors.append(f"event {i} has unknown type {event.get('type')!r}")
        op = event.get("op")
        if op is not None:
            if not isinstance(op, dict) or op.get("type") not in KNOWN_OPS:
                errors.append(f"event {i} has unknown op")
    expect = trace.get("expect") or {}
    assertions = expect.get("assertions") if isinstance(expect, dict) else None
    if assertions is None:
        errors.append("expect.assertions is required")
        assertions = []
    seen = set()
    for assertion in assertions:
        if not isinstance(assertion, dict):
            errors.append("assertion is not an object")
            continue
        aid = assertion.get("id")
        if not aid or aid in seen:
            errors.append(f"bad assertion id {aid!r}")
        seen.add(aid)
        if assertion.get("type") not in KNOWN_ASSERTIONS:
            errors.append(f"unknown assertion type {assertion.get('type')!r}")
    return errors
