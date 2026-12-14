package sim

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/ryoikedaa/paxos-failure-replay/internal/trace"
)

func sel(typ, from, to string, slot, ballot, nth int, archive bool) trace.Select {
	return trace.Select{Type: typ, From: from, To: to, Slot: slot, Ballot: ballot, Nth: nth, Archive: archive}
}

type devScenario struct {
	ID             string
	Family         string
	Mechanism      string
	BugVariant     string
	AssertionID    string
	ExpectedReason string
	Trigger        string
	Bug            string
	Trace          *trace.Trace
}

func devScenarios() []devScenario {
	return []devScenario{
		forgetAcceptedQuorum(),
		forgetAcceptedSingle(),
		quorumOnePut(),
		retryAppendCommitted(),
		retryAppendInflight(),
		mismatchPut(),
		reorderAppend(),
		restartDropsAccept(),
		staleLocalGet(),
		dupLearnAppend(),
		delayedLowerAccept(),
		clientIDIgnored(),
	}
}

func forgetAcceptedQuorum() devScenario {
	b := newTrace("forget-accepted-quorum")
	b.submit("r1", "c1", "q1", "put", "k", "a")
	b.rounds(4) // decided; learns are in flight
	b.dropAll(&trace.Select{Type: "learn"})
	b.submit("r3", "c2", "q2", "put", "k", "b")
	b.rounds(6)
	b.chosen("slot1", 1, "put", "k", "a", "c1", "q1")
	return devScenario{
		ID: "forget-accepted-quorum", Family: "paxos_safety", Mechanism: "forget_accepted",
		BugVariant: "forget_accepted", AssertionID: "slot1", ExpectedReason: "chosen-mismatch",
		Trigger: "A majority accepted put k=a and the learn messages were dropped. A higher ballot then ran for put k=b.",
		Bug:     "Promises omit the previously accepted value, so the new proposer chooses a different command for the same slot.",
		Trace:   b.trace(),
	}
}

func forgetAcceptedSingle() devScenario {
	b := newTrace("forget-accepted-single")
	b.submit("r1", "c1", "q1", "put", "k", "a")
	b.deliverAll(nil)
	b.deliverAll(nil)
	b.deliver(sel("accept", "", "", 0, 0, 0, false))
	// Only the first accept (r1) is delivered. Drop the rest so it is not chosen.
	b.dropAll(&trace.Select{Type: "accept"})
	b.submit("r3", "c2", "q2", "put", "k", "b")
	b.rounds(6)
	b.chosen("slot1", 1, "put", "k", "a", "c1", "q1")
	return devScenario{
		ID: "forget-accepted-single", Family: "paxos_safety", Mechanism: "forget_accepted",
		BugVariant: "forget_accepted", AssertionID: "slot1", ExpectedReason: "chosen-mismatch",
		Trigger: "Only r1 has accepted put k=a. A higher ballot from r3 must adopt that value.",
		Bug:     "The promise hides the accepted value, and the new proposer overwrites it.",
		Trace:   b.trace(),
	}
}

func quorumOnePut() devScenario {
	b := newTrace("quorum-one-put")
	b.submit("r1", "c1", "q1", "put", "k", "a")
	b.deliver(sel("prepare", "", "r1", 0, 0, 0, false))
	b.deliver(sel("prepare", "", "r3", 0, 0, 0, false))
	b.dropAll(&trace.Select{Type: "prepare", To: "r2"})
	b.deliverAll(&trace.Select{Type: "promise"})
	b.deliver(sel("accept", "", "r1", 0, 0, 0, false))
	b.deliver(sel("accept", "", "r3", 0, 0, 0, false))
	b.dropAll(&trace.Select{Type: "accept"})
	b.deliverAll(&trace.Select{Type: "accepted"})
	b.dropAll(&trace.Select{Type: "learn"})
	b.submit("r2", "c2", "q2", "put", "k", "b")
	b.deliver(sel("prepare", "r2", "r2", 0, 0, 0, false))
	b.deliver(sel("promise", "r2", "r2", 0, 0, 0, false))
	b.deliverAll(&trace.Select{Type: "prepare"})
	b.deliverAll(&trace.Select{Type: "promise"})
	b.deliverAll(&trace.Select{Type: "accept"})
	b.deliverAll(&trace.Select{Type: "accepted"})
	b.deliverAll(&trace.Select{Type: "learn"})
	b.chosen("slot1", 1, "put", "k", "a", "c1", "q1")
	return devScenario{
		ID: "quorum-one-put", Family: "paxos_safety", Mechanism: "quorum_of_one",
		BugVariant: "quorum_of_one", AssertionID: "slot1", ExpectedReason: "chosen-mismatch",
		Trigger: "put k=a is chosen by r1 and r3. r2 then collects its own promise before any promise that reports the accepted value.",
		Bug:     "A proposer treats one promise as a quorum and keeps its own value instead of the previously accepted one.",
		Trace:   b.trace(),
	}
}

func retryAppendCommitted() devScenario {
	b := newTrace("retry-append-committed")
	b.submit("r1", "c1", "q1", "append", "k", "-x")
	b.rounds(5)
	b.retry("r1", "c1", "q1", "append", "k", "-x")
	b.rounds(5)
	b.kv("kv-k", "k", "-x")
	b.result("req", "c1", "q1", "ok", "-x", true)
	return devScenario{
		ID: "retry-append-committed", Family: "request_identity", Mechanism: "reexecute_retry",
		BugVariant: "reexecute_retry", AssertionID: "kv-k", ExpectedReason: "kv-mismatch",
		Trigger: "An append commits, the client retries the same request id and payload, and the schedule delivers another full round.",
		Bug:     "The leader appends again instead of returning the replicated result.",
		Trace:   b.trace(),
	}
}

func retryAppendInflight() devScenario {
	b := newTrace("retry-append-inflight")
	b.submit("r1", "c1", "q1", "append", "k", "-x")
	b.retry("r1", "c1", "q1", "append", "k", "-x")
	b.rounds(12)
	b.kv("kv-k", "k", "-x")
	return devScenario{
		ID: "retry-append-inflight", Family: "request_identity", Mechanism: "reexecute_inflight",
		BugVariant: "reexecute_inflight", AssertionID: "kv-k", ExpectedReason: "kv-mismatch",
		Trigger: "The client retries an append before the first proposal has finished, and the schedule runs long enough to commit two slots.",
		Bug:     "The leader queues a second copy of an in-flight request.",
		Trace:   b.trace(),
	}
}

func mismatchPut() devScenario {
	b := newTrace("mismatch-put")
	commitPut(b, "r1", "c1", "q1", "k", "a")
	b.retry("r1", "c1", "q1", "put", "k", "b")
	b.rounds(5)
	b.kv("kv-k", "k", "a")
	b.result("req", "c1", "q1", "mismatch", "", false)
	return devScenario{
		ID: "mismatch-put", Family: "request_identity", Mechanism: "mismatch_executes",
		BugVariant: "mismatch_executes", AssertionID: "req", ExpectedReason: "status-mismatch",
		Trigger: "A put commits, then the same client and request id is retried with a different value.",
		Bug:     "The cluster executes the new payload instead of rejecting it.",
		Trace:   b.trace(),
	}
}

func reorderAppend() devScenario {
	b := newTrace("reorder-append")
	b.submit("r1", "c1", "q1", "append", "k", "a")
	b.rounds(4)
	b.submit("r1", "c2", "q2", "append", "k", "b")
	for _, typ := range []string{"prepare", "promise", "accept", "accepted"} {
		b.deliverAll(&trace.Select{Type: typ, Slot: 2})
	}
	b.deliverAll(&trace.Select{Type: "learn", Slot: 2})
	b.deliverAll(&trace.Select{Type: "learn", Slot: 1})
	b.kv("kv-k", "k", "ab")
	return devScenario{
		ID: "reorder-append", Family: "log_and_read", Mechanism: "apply_out_of_order",
		BugVariant: "apply_out_of_order", AssertionID: "kv-k", ExpectedReason: "kv-mismatch",
		Trigger: "Slot 2 is learned before slot 1. The operations are appends, so apply order is visible.",
		Bug:     "A replica applies a chosen slot before the prefix is complete.",
		Trace:   b.trace(),
	}
}

func restartDropsAccept() devScenario {
	b := newTrace("restart-drops-accept")
	b.submit("r1", "c1", "q1", "put", "k", "a")
	b.deliver(sel("prepare", "", "r1", 0, 0, 0, false))
	b.deliver(sel("prepare", "", "r2", 0, 0, 0, false))
	b.dropAll(&trace.Select{Type: "prepare", To: "r3"})
	b.deliverAll(&trace.Select{Type: "promise"})
	b.deliver(sel("accept", "", "r1", 0, 0, 0, false))
	b.deliver(sel("accept", "", "r2", 0, 0, 0, false))
	b.dropAll(&trace.Select{Type: "accept"})
	b.deliverAll(&trace.Select{Type: "accepted"})
	b.dropAll(&trace.Select{Type: "learn"})
	b.restart("r2")
	b.submit("r3", "c2", "q2", "put", "k", "b")
	b.deliver(sel("prepare", "r3", "r2", 0, 0, 0, false))
	b.deliver(sel("prepare", "r3", "r3", 0, 0, 0, false))
	b.dropAll(&trace.Select{Type: "prepare", To: "r1"})
	b.deliverAll(&trace.Select{Type: "promise"})
	b.deliver(sel("accept", "", "r2", 0, 0, 0, false))
	b.deliver(sel("accept", "", "r3", 0, 0, 0, false))
	b.dropAll(&trace.Select{Type: "accept"})
	b.deliverAll(&trace.Select{Type: "accepted"})
	b.deliverAll(&trace.Select{Type: "learn"})
	b.chosen("slot1", 1, "put", "k", "a", "c1", "q1")
	return devScenario{
		ID: "restart-drops-accept", Family: "paxos_safety", Mechanism: "volatile_accepts",
		BugVariant: "volatile_accepts", AssertionID: "slot1", ExpectedReason: "chosen-mismatch",
		Trigger: "r1 and r2 accept put k=a and r1 observes the quorum. Learns are dropped, r2 restarts, and r3 proposes put k=b to r2 and r3.",
		Bug:     "Restart drops the accepted proposal, so the new majority does not see it.",
		Trace:   b.trace(),
	}
}

func staleLocalGet() devScenario {
	b := newTrace("stale-local-get")
	b.submit("r1", "c1", "q1", "put", "k", "fresh")
	b.rounds(4)
	b.deliver(sel("learn", "", "r1", 0, 0, 0, false))
	b.deliver(sel("learn", "", "r2", 0, 0, 0, false))
	b.dropAll(&trace.Select{Type: "learn", To: "r3"})
	b.submit("r3", "c2", "q2", "get", "k", "")
	b.rounds(12)
	b.result("req", "c2", "q2", "ok", "fresh", true)
	return devScenario{
		ID: "stale-local-get", Family: "log_and_read", Mechanism: "stale_read",
		BugVariant: "stale_read", AssertionID: "req", ExpectedReason: "result-mismatch",
		Trigger: "A put is learned by r1 and r2 only. A get is then submitted to r3, which has not applied it.",
		Bug:     "Get returns the replica's local map instead of taking a slot in the log.",
		Trace:   b.trace(),
	}
}

func dupLearnAppend() devScenario {
	b := newTrace("dup-learn-append")
	b.submit("r1", "c1", "q1", "append", "k", "-x")
	b.rounds(5)
	b.duplicate(sel("learn", "r1", "r2", 1, 0, 0, true))
	b.deliver(sel("learn", "r1", "r2", 1, 0, 0, false))
	b.kv("kv-k", "k", "-x")
	return devScenario{
		ID: "dup-learn-append", Family: "request_identity", Mechanism: "double_apply",
		BugVariant: "double_apply", AssertionID: "kv-k", ExpectedReason: "kv-mismatch",
		Trigger: "An append commits, then a learn that was already delivered to r2 is duplicated and delivered again.",
		Bug:     "Applying a learn is not idempotent, so the append runs twice on r2.",
		Trace:   b.trace(),
	}
}

func delayedLowerAccept() devScenario {
	b := newTrace("delayed-lower-accept")
	b.submit("r1", "c1", "q1", "put", "k", "a")
	b.deliverAll(&trace.Select{Type: "prepare"})
	b.submit("r2", "c2", "q2", "put", "k", "b")
	b.deliverAll(&trace.Select{Type: "prepare"})
	b.deliverAll(&trace.Select{Type: "promise", Ballot: 2})
	b.deliverAll(&trace.Select{Type: "accept", Ballot: 2})
	b.deliverAll(&trace.Select{Type: "accepted", Ballot: 2})
	b.deliverAll(&trace.Select{Type: "learn"})
	b.deliverAll(&trace.Select{Type: "promise", Ballot: 1})
	b.deliverAll(&trace.Select{Type: "accept", Ballot: 1})
	b.deliverAll(&trace.Select{Type: "accepted", Ballot: 1})
	b.chosen("slot1", 1, "put", "k", "b", "c2", "q2")
	return devScenario{
		ID: "delayed-lower-accept", Family: "paxos_safety", Mechanism: "accept_lower_ballot",
		BugVariant: "accept_lower_ballot", AssertionID: "slot1", ExpectedReason: "chosen-mismatch",
		Trigger: "Ballot 2 chooses put k=b. Stale ballot-1 promises and accepts are delivered afterward.",
		Bug:     "An acceptor accepts a ballot below the one it has already promised, so the stale value is also chosen.",
		Trace:   b.trace(),
	}
}

func clientIDIgnored() devScenario {
	b := newTrace("client-id-ignored")
	commitPut(b, "r1", "c1", "same", "k1", "a")
	b.submit("r1", "c2", "same", "put", "k2", "b")
	b.rounds(5)
	b.kv("kv-k2", "k2", "b")
	return devScenario{
		ID: "client-id-ignored", Family: "request_identity", Mechanism: "dedup_ignores_client",
		BugVariant: "dedup_ignores_client", AssertionID: "kv-k2", ExpectedReason: "kv-mismatch",
		Trigger: "c1 commits a put under request id same. c2 then submits a different put with the same request id.",
		Bug:     "Dedup uses the request id alone, so the second client is treated as a mismatched retry and is not executed.",
		Trace:   b.trace(),
	}
}

func TestDevScenarioPairs(t *testing.T) {
	for _, sc := range devScenarios() {
		sc := sc
		t.Run(sc.ID, func(t *testing.T) {
			ref := runVariant(t, sc.Trace, "reference")
			if ref.Code != 0 {
				t.Fatalf("reference code %d %s\n%s\n%#v", ref.Code, ref.Err, ref.Debug, ref.Assertions)
			}
			bug := runVariant(t, sc.Trace, sc.BugVariant)
			requireAssertion(t, bug, sc.AssertionID, sc.ExpectedReason)
		})
	}
}

func TestExportDevTraces(t *testing.T) {
	if os.Getenv("EXPORT_TRACES") != "1" {
		t.Skip("set EXPORT_TRACES=1 to write testdata")
	}
	root := filepath.Join("..", "..", "testdata")
	traceDir := filepath.Join(root, "traces")
	if err := os.MkdirAll(traceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := struct {
		Version int                 `json:"version"`
		Suite   string              `json:"suite"`
		Cases   []map[string]string `json:"cases"`
	}{Version: 1, Suite: "dev"}
	for _, sc := range devScenarios() {
		data, err := json.MarshalIndent(sc.Trace, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		data = append(data, '\n')
		path := filepath.Join(traceDir, sc.ID+".json")
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		manifest.Cases = append(manifest.Cases, map[string]string{
			"id":                sc.ID,
			"trace":             "traces/" + sc.ID + ".json",
			"family":            sc.Family,
			"mechanism":         sc.Mechanism,
			"bug_variant":       sc.BugVariant,
			"reference_variant": "reference",
			"assertion_id":      sc.AssertionID,
			"expected_reason":   sc.ExpectedReason,
			"trigger":           sc.Trigger,
			"bug":               sc.Bug,
		})
	}
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	raw = append(raw, '\n')
	if err := os.WriteFile(filepath.Join(root, "manifest.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}
