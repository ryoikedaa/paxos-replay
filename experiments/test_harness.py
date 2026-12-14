"""Evaluation harness tests. Fixture and baseline numbers come from the runner."""

import json
import subprocess
import tempfile
import unittest
from pathlib import Path

from experiments import config
from experiments.baseline import generate
from experiments.harness import classify, run_live
from experiments.schema import validate_trace

ROOT = Path(__file__).resolve().parents[1]


class SchemaTest(unittest.TestCase):
    def test_rejects_unknown_event(self):
        errors = validate_trace({
            "version": 1,
            "id": "x",
            "events": [{"seq": 1, "type": "explode"}],
            "expect": {"assertions": []},
        })
        self.assertTrue(any("unknown type" in err for err in errors))

    def test_rejects_bad_seq(self):
        errors = validate_trace({
            "version": 1,
            "id": "x",
            "events": [{"seq": 2, "type": "restart", "actor": "r1"}],
            "expect": {"assertions": []},
        })
        self.assertTrue(errors)


class BaselineIsolationTest(unittest.TestCase):
    def test_source_has_no_oracle_paths(self):
        text = (ROOT / "experiments" / "baseline.py").read_text()
        self.assertNotIn("sanity", text)
        self.assertNotIn("heldout", text)
        self.assertNotIn("bug_variant", text)

    def test_clear_report_returns_one_trace(self):
        report = 'The client retried an append after the response was lost. key "acct" value "-z" client "ca" request "ra".'
        traces = generate(report, config.CANDIDATE_BUDGET)
        self.assertEqual(len(traces), 1)
        self.assertEqual(validate_trace(traces[0]), [])

    def test_vague_report_returns_nothing(self):
        report = "The balance field on the account record changed twice during a busy minute. Operators expected a single update."
        self.assertEqual(generate(report, config.CANDIDATE_BUDGET), [])


class ClassifyTest(unittest.TestCase):
    def test_credit(self):
        ref = {"exit_code": 0, "assertions": [{"id": "kv", "pass": True}]}
        bug = {"exit_code": 1, "assertions": [{"id": "kv", "pass": False, "reason": "kv-mismatch"}]}
        self.assertEqual(classify(ref, bug), "credit")

    def test_invalid_not_credit(self):
        ref = {"exit_code": 0, "assertions": []}
        bug = {"exit_code": 2, "status": "invalid_input", "assertions": []}
        self.assertEqual(classify(ref, bug), "invalid")

    def test_stall_not_credit(self):
        self.assertEqual(classify({"exit_code": 0}, {"exit_code": 3}), "stall")

    def test_tool_error_not_credit(self):
        self.assertEqual(classify({"exit_code": 0}, {"exit_code": 4}), "execution_error")

    def test_both_pass_is_miss(self):
        self.assertEqual(classify({"exit_code": 0}, {"exit_code": 0}), "miss")

    def test_reference_failure_is_wrong(self):
        bug = {"exit_code": 1, "assertions": [{"id": "kv", "pass": False}]}
        self.assertEqual(classify({"exit_code": 1}, bug), "wrong_failure")

    def test_invariant_only_is_not_credit(self):
        ref = {"exit_code": 0, "assertions": []}
        bug = {"exit_code": 1, "assertions": [{"id": "inv-single-chosen", "pass": False, "reason": "chosen-mismatch"}]}
        self.assertEqual(classify(ref, bug), "wrong_failure")


class LiveModeTest(unittest.TestCase):
    def test_live_mode_does_not_score(self):
        report = run_live()
        self.assertEqual(report["live_llm"], "not_run")
        self.assertFalse(report["llm"])
        self.assertEqual(report["credited"], 0)
        self.assertEqual(report["total"], 0)
        self.assertEqual(report["cases"], [])


class ReplayIntegrationTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.binary = ROOT / "bin" / "replay"
        subprocess.run(["go", "build", "-o", str(cls.binary), "./cmd/replay"], cwd=ROOT, check=True)

    def test_malformed_trace_is_not_a_pass(self):
        proc = subprocess.run(
            [str(self.binary), "replay", "--trace", str(self._bad_trace()), "--variant", "reference"],
            cwd=ROOT,
            text=True,
            capture_output=True,
        )
        self.assertEqual(proc.returncode, 2)
        self.assertIn("invalid input", proc.stdout)
        self.assertNotIn("result: pass", proc.stdout)

    def _bad_trace(self):
        folder = ROOT / "bin"
        folder.mkdir(exist_ok=True)
        path = folder / "bad-trace.json"
        path.write_text('{"version":1,"id":"bad","events":[{"seq":1,"type":"nope"}],"expect":{"assertions":[]}}\n')
        return path

    def test_clear_reports_credit_and_vague_do_not(self):
        from experiments.harness import load_cases, score_cases

        cases = load_cases()
        self.assertEqual(len(cases), 20)
        grouped = {}
        for case in cases:
            grouped[case["id"]] = generate(case["report"], config.CANDIDATE_BUDGET)
        _rows, counts = score_cases(self.binary, cases, grouped)
        self.assertEqual(counts["dataset_error"], 0)
        credited = [row["id"] for row in _rows if row["outcome"] == "credit"]
        empty = [row["id"] for row in _rows if row["outcome"] == "no_candidate"]
        self.assertEqual(credited, [f"h{i:02d}" for i in range(1, 13)])
        self.assertEqual(empty, [f"h{i:02d}" for i in range(13, 21)])
        self.assertEqual(counts["credit"], len(credited))
        self.assertEqual(counts["no_candidate"], len(empty))
        self.assertEqual(counts["invalid"], 0)
        self.assertEqual(counts["execution_error"], 0)

    def test_fixture_is_a_scorer_smoke_test(self):
        from experiments.harness import run_fixture

        report = run_fixture(self.binary)
        self.assertFalse(report["llm"])
        self.assertEqual(report["live_llm"], "not_run")
        self.assertEqual(report["total"], 3)
        self.assertEqual(report["credited"], 3)
        self.assertIn("not model output", report["note"])


if __name__ == "__main__":
    unittest.main()
