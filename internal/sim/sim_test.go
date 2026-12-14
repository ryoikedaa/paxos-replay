package sim

import (
	"strings"
	"testing"

	"github.com/ryoikedaa/paxos-failure-replay/internal/trace"
	"github.com/ryoikedaa/paxos-failure-replay/internal/variant"
)

func strPtr(s string) *string { return &s }

type builder struct {
	tr trace.Trace
}

func newTrace(id string) *builder {
	return &builder{tr: trace.Trace{
		Version: trace.Version,
		ID:      id,
		Bounds:  trace.Bounds{MaxSteps: 500, MaxMessagesPerStep: 64},
	}}
}

func (b *builder) add(ev trace.Event) {
	ev.Seq = len(b.tr.Events) + 1
	b.tr.Events = append(b.tr.Events, ev)
}

func (b *builder) submit(leader, client, req, op, key, value string) {
	b.add(trace.Event{
		Type: "submit", Leader: leader, ClientID: client, RequestID: req,
		Op: &trace.Op{Type: op, Key: key, Value: value},
	})
}

func (b *builder) retry(leader, client, req, op, key, value string) {
	b.add(trace.Event{
		Type: "retry", Leader: leader, ClientID: client, RequestID: req,
		Op: &trace.Op{Type: op, Key: key, Value: value},
	})
}

func (b *builder) deliverAll(sel *trace.Select) {
	b.add(trace.Event{Type: "deliver_all", Select: sel})
}

func (b *builder) deliver(sel trace.Select) {
	b.add(trace.Event{Type: "deliver", Select: &sel})
}

func (b *builder) dropAll(sel *trace.Select) {
	b.add(trace.Event{Type: "drop_all", Select: sel})
}

func (b *builder) restart(id string) {
	b.add(trace.Event{Type: "restart", Actor: id})
}

func (b *builder) duplicate(sel trace.Select) {
	b.add(trace.Event{Type: "duplicate", Select: &sel})
}

func (b *builder) rounds(n int) {
	for i := 0; i < n; i++ {
		b.deliverAll(nil)
	}
}

func (b *builder) kv(id, key, value string, replicas ...string) {
	b.tr.Expect.Assertions = append(b.tr.Expect.Assertions, trace.Assertion{
		ID: id, Type: "kv_equal", Key: key, Value: strPtr(value), Replicas: replicas,
	})
}

func (b *builder) chosen(id string, slot int, op, key, value, client, req string) {
	b.tr.Expect.Assertions = append(b.tr.Expect.Assertions, trace.Assertion{
		ID: id, Type: "single_chosen", Slot: slot,
		Op:        &trace.Op{Type: op, Key: key, Value: value},
		ClientID:  client,
		RequestID: req,
	})
}

func (b *builder) result(id, client, req, status, value string, checkValue bool) {
	a := trace.Assertion{ID: id, Type: "request_result", ClientID: client, RequestID: req, Status: status}
	if checkValue {
		a.Value = strPtr(value)
	}
	b.tr.Expect.Assertions = append(b.tr.Expect.Assertions, a)
}

func (b *builder) trace() *trace.Trace {
	cp := b.tr
	cp.Events = append([]trace.Event(nil), b.tr.Events...)
	cp.Expect.Assertions = append([]trace.Assertion(nil), b.tr.Expect.Assertions...)
	return &cp
}

func runVariant(t *testing.T, tr *trace.Trace, name string) Result {
	t.Helper()
	v, err := variant.Parse(name)
	if err != nil {
		t.Fatal(err)
	}
	res := Run(tr, v, Options{Verbose: true})
	if res.Code == 2 || res.Code == 3 || res.Code == 4 {
		t.Log(res.Debug)
	}
	return res
}

func requirePass(t *testing.T, res Result) {
	t.Helper()
	if res.Code != 0 {
		t.Fatalf("code %d status %s err %s\n%s\nassertions %#v", res.Code, res.Status, res.Err, res.Debug, res.Assertions)
	}
}

func requireAssertion(t *testing.T, res Result, id, reason string) {
	t.Helper()
	if res.Code != 1 {
		t.Fatalf("code %d, want assertion failure: %s\n%s", res.Code, res.Err, res.Debug)
	}
	for _, a := range res.Assertions {
		if a.ID == id {
			if a.Pass {
				t.Fatalf("assertion %s passed, want failure", id)
			}
			if reason != "" && !strings.Contains(a.Reason, reason) {
				t.Fatalf("assertion %s reason %q, want substring %q", id, a.Reason, reason)
			}
			return
		}
	}
	t.Fatalf("missing assertion %s in %#v", id, res.Assertions)
}

func commitPut(b *builder, leader, client, req, key, value string) {
	b.submit(leader, client, req, "put", key, value)
	b.rounds(5)
}

func TestHappyPut(t *testing.T) {
	b := newTrace("happy-put")
	commitPut(b, "r1", "c1", "q1", "k", "a")
	b.kv("kv-k", "k", "a")
	b.chosen("slot1", 1, "put", "k", "a", "c1", "q1")
	b.result("req", "c1", "q1", "ok", "a", true)
	res := runVariant(t, b.trace(), "reference")
	requirePass(t, res)
}

func TestQuorumRequiresTwoPromises(t *testing.T) {
	b := newTrace("quorum-promises")
	b.submit("r1", "c1", "q1", "put", "k", "a")
	b.deliverAll(nil) // prepares -> promises
	b.deliver(trace.Select{Type: "promise", Nth: 0})
	res := runVariant(t, b.trace(), "reference")
	if res.Code != 0 && res.Code != 1 {
		t.Fatal(res.Err, res.Debug)
	}
	accepts := 0
	for _, line := range strings.Split(res.Debug, "\n") {
		if strings.Contains(line, "final inflight:") {
			break
		}
	}
	// After one promise, reference must not have entered accept phase.
	if strings.Contains(res.Debug, "accept-phase") {
		t.Fatalf("reference entered accept phase after one promise\n%s", res.Debug)
	}
	bug := runVariant(t, b.trace(), "quorum_of_one")
	if !strings.Contains(bug.Debug, "accept-phase") {
		t.Fatalf("quorum_of_one did not enter accept phase\n%s", bug.Debug)
	}
	_ = accepts
}

func TestQuorumOfOneChoosesConflict(t *testing.T) {
	b := newTrace("quorum-conflict")
	// Choose A on r1 with accepts only at r1 and r3, so r2 has no accepted value.
	b.submit("r1", "c1", "q1", "put", "k", "a")
	b.deliver(trace.Select{Type: "prepare", To: "r1"})
	b.deliver(trace.Select{Type: "prepare", To: "r3"})
	b.dropAll(&trace.Select{Type: "prepare", To: "r2"})
	b.deliverAll(&trace.Select{Type: "promise"})
	b.deliver(trace.Select{Type: "accept", To: "r1"})
	b.deliver(trace.Select{Type: "accept", To: "r3"})
	b.dropAll(&trace.Select{Type: "accept"})
	b.deliverAll(&trace.Select{Type: "accepted"})
	b.dropAll(&trace.Select{Type: "learn"})

	b.submit("r2", "c2", "q2", "put", "k", "b")
	// Bug decides on the empty self promise before it sees r1's accepted value.
	b.deliver(trace.Select{Type: "prepare", From: "r2", To: "r2"})
	b.deliver(trace.Select{Type: "promise", From: "r2", To: "r2"})
	b.deliverAll(&trace.Select{Type: "prepare"})
	b.deliverAll(&trace.Select{Type: "promise"})
	b.deliverAll(&trace.Select{Type: "accept"})
	b.deliverAll(&trace.Select{Type: "accepted"})
	b.deliverAll(&trace.Select{Type: "learn"})
	b.chosen("slot1", 1, "put", "k", "a", "c1", "q1")

	ref := runVariant(t, b.trace(), "reference")
	requirePass(t, ref)
	bug := runVariant(t, b.trace(), "quorum_of_one")
	requireAssertion(t, bug, "slot1", "chosen-mismatch")
}

func TestPreviouslyAcceptedValueIsAdopted(t *testing.T) {
	b := newTrace("adopt-accepted")
	// Only r1 accepts the first value. A higher ballot must adopt it.
	b.submit("r1", "c1", "q1", "put", "k", "a")
	b.deliverAll(nil) // prepares -> promises
	b.deliverAll(nil) // promises -> accepts
	b.deliver(trace.Select{Type: "accept", To: "r1"})
	b.dropAll(&trace.Select{Type: "accept"})
	// No quorum of accepted replies, so the value is not chosen yet.

	b.submit("r3", "c2", "q2", "put", "k", "b")
	b.rounds(5)
	b.chosen("slot1", 1, "put", "k", "a", "c1", "q1")

	ref := runVariant(t, b.trace(), "reference")
	requirePass(t, ref)
	bug := runVariant(t, b.trace(), "forget_accepted")
	requireAssertion(t, bug, "slot1", "chosen-mismatch")
}

func TestSlotOrderAppend(t *testing.T) {
	b := newTrace("slot-order")
	b.submit("r1", "c1", "q1", "append", "k", "a")
	b.rounds(4) // through decision; learns sit in flight
	b.submit("r1", "c2", "q2", "append", "k", "b")
	for _, typ := range []string{"prepare", "promise", "accept", "accepted"} {
		b.deliverAll(&trace.Select{Type: typ, Slot: 2})
	}
	b.deliverAll(&trace.Select{Type: "learn", Slot: 2})
	b.deliverAll(&trace.Select{Type: "learn", Slot: 1})
	b.kv("kv-k", "k", "ab")

	ref := runVariant(t, b.trace(), "reference")
	requirePass(t, ref)
	bug := runVariant(t, b.trace(), "apply_out_of_order")
	requireAssertion(t, bug, "kv-k", "kv-mismatch")
}

func TestDuplicateRetryReturnsOriginal(t *testing.T) {
	b := newTrace("retry-once")
	b.submit("r1", "c1", "q1", "append", "k", "a")
	b.rounds(5)
	b.retry("r1", "c1", "q1", "append", "k", "a")
	b.rounds(5)
	b.kv("kv-k", "k", "a")
	b.result("req", "c1", "q1", "ok", "a", true)

	ref := runVariant(t, b.trace(), "reference")
	requirePass(t, ref)
	committed := runVariant(t, b.trace(), "reexecute_retry")
	requireAssertion(t, committed, "kv-k", "kv-mismatch")

	inflight := newTrace("retry-inflight")
	inflight.submit("r1", "c1", "q1", "append", "k", "a")
	inflight.retry("r1", "c1", "q1", "append", "k", "a")
	inflight.rounds(12)
	inflight.kv("kv-k", "k", "a")
	ref = runVariant(t, inflight.trace(), "reference")
	requirePass(t, ref)
	bug := runVariant(t, inflight.trace(), "reexecute_inflight")
	requireAssertion(t, bug, "kv-k", "kv-mismatch")
}

func TestMismatchPayloadRejected(t *testing.T) {
	b := newTrace("mismatch")
	commitPut(b, "r1", "c1", "q1", "k", "a")
	b.retry("r1", "c1", "q1", "put", "k", "b")
	b.rounds(5)
	b.kv("kv-k", "k", "a")
	b.result("req", "c1", "q1", "mismatch", "", false)

	ref := runVariant(t, b.trace(), "reference")
	requirePass(t, ref)
	bug := runVariant(t, b.trace(), "mismatch_executes")
	requireAssertion(t, bug, "req", "status-mismatch")
}

func TestSelectMissIsInvalid(t *testing.T) {
	b := newTrace("bad-select")
	b.deliver(trace.Select{Type: "learn"})
	res := runVariant(t, b.trace(), "reference")
	if res.Code != 2 {
		t.Fatalf("code %d, want 2 (%s)", res.Code, res.Err)
	}
	if res.Status == "pass" {
		t.Fatal("invalid trace counted as pass")
	}
}
