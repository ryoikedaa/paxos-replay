package suite

import (
	"strings"
	"testing"

	"github.com/ryoikedaa/paxos-failure-replay/internal/sim"
)

func TestBehavioralRejectsNonAssertions(t *testing.T) {
	pass := sim.Result{Code: 0, Status: "pass"}
	assertionFail := sim.Result{
		Code: 1, Status: "assertion_failed",
		Assertions: []sim.AssertionResult{{ID: "kv-k", Pass: false, Reason: "kv-mismatch on r2"}},
	}
	ok, _ := Behavioral(pass, assertionFail, "kv-k", "kv-mismatch")
	if !ok {
		t.Fatal("expected detection")
	}
	cases := []struct {
		name string
		ref  sim.Result
		bug  sim.Result
	}{
		{"invalid bug", pass, sim.Result{Code: 2, Status: "invalid_input"}},
		{"stall bug", pass, sim.Result{Code: 3, Status: "step_bound"}},
		{"tool bug", pass, sim.Result{Code: 4, Status: "tool_error"}},
		{"bug pass", pass, sim.Result{Code: 0, Status: "pass"}},
		{"ref invalid", sim.Result{Code: 2, Status: "invalid_input"}, assertionFail},
		{"wrong assertion", pass, sim.Result{Code: 1, Status: "assertion_failed", Assertions: []sim.AssertionResult{{ID: "other", Pass: false, Reason: "kv-mismatch"}}}},
		{"wrong reason", pass, sim.Result{Code: 1, Status: "assertion_failed", Assertions: []sim.AssertionResult{{ID: "kv-k", Pass: false, Reason: "status-mismatch"}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ok, why := Behavioral(tc.ref, tc.bug, "kv-k", "kv-mismatch")
			if ok {
				t.Fatalf("counted as detection: %s", why)
			}
			if strings.TrimSpace(why) == "" {
				t.Fatal("missing reason")
			}
		})
	}
}

func TestSuiteRepeatable(t *testing.T) {
	m, dir, err := Load("../../testdata/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Cases) != 12 {
		t.Fatalf("cases %d", len(m.Cases))
	}
	report, err := Run(m, dir, "test", 2)
	if err != nil {
		t.Fatal(err)
	}
	if report.PairsTotal != 24 {
		t.Fatalf("pairs total %d", report.PairsTotal)
	}
	if report.PairsBehavioralAndRepeatable != 24 {
		for _, c := range report.Cases {
			if c.PairsCounted != 2 {
				t.Errorf("%s counted %d behavioral %d stable %v reason %s",
					c.ID, c.PairsCounted, c.BehavioralPasses, c.DigestsStable, firstReason(c))
			}
		}
		t.Fatalf("counted %d", report.PairsBehavioralAndRepeatable)
	}
}

func firstReason(c CaseReport) string {
	if len(c.Repeats) == 0 {
		return ""
	}
	return c.Repeats[0].Reason
}
