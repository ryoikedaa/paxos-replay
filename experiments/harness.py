"""Generate candidates and score them with the local replay tool."""

import argparse
import json
import subprocess
import sys
import tempfile
from pathlib import Path

from experiments import config
from experiments.baseline import generate as baseline_generate
from experiments.schema import validate_trace

ROOT = Path(__file__).resolve().parents[1]
HELD_OUT = Path(__file__).resolve().parent / "heldout"
FIXTURES = Path(__file__).resolve().parent / "fixtures"


def build_replay():
    bindir = ROOT / "bin"
    bindir.mkdir(exist_ok=True)
    binary = bindir / "replay"
    subprocess.run(
        ["go", "build", "-o", str(binary), "./cmd/replay"],
        cwd=ROOT,
        check=True,
    )
    return binary


def load_cases():
    payload = json.loads((HELD_OUT / "cases.json").read_text())
    return payload["cases"]


def replay(binary, trace, variant):
    with tempfile.TemporaryDirectory() as tmp:
        folder = Path(tmp)
        trace_path = folder / "trace.json"
        out_path = folder / "out.json"
        trace_path.write_text(json.dumps(trace, indent=2) + "\n")
        proc = subprocess.run(
            [str(binary), "replay", "--trace", str(trace_path), "--variant", variant, "--json", str(out_path)],
            cwd=ROOT,
            text=True,
            capture_output=True,
        )
        if not out_path.exists():
            return {
                "exit_code": proc.returncode,
                "status": "tool_error",
                "error": proc.stderr.strip() or proc.stdout.strip() or "no json output",
                "assertions": [],
            }
        data = json.loads(out_path.read_text())
        data["exit_code"] = proc.returncode
        return data


def classify(ref, bug):
    if ref is None or bug is None:
        return "execution_error"
    for result in (ref, bug):
        code = result.get("exit_code")
        if code == 2:
            return "invalid"
        if code == 3:
            return "stall"
        if code == 4 or code not in (0, 1, 2, 3):
            return "execution_error"
    if ref.get("exit_code") != 0:
        return "wrong_failure"
    if bug.get("exit_code") == 0:
        return "miss"
    if bug.get("exit_code") != 1:
        return "wrong_failure"
    failed = [
        item for item in bug.get("assertions") or []
        if not item.get("pass") and not str(item.get("id", "")).startswith("inv-")
    ]
    if not failed:
        return "wrong_failure"
    return "credit"


def sanity_check(binary, case):
    path = HELD_OUT / case["sanity_trace"]
    trace = json.loads(path.read_text())
    ref = replay(binary, trace, "reference")
    bug = replay(binary, trace, case["bug_variant"])
    ok = ref.get("exit_code") == 0 and bug.get("exit_code") == 1
    named = False
    if ok:
        for item in bug.get("assertions") or []:
            if item.get("id") == case["assertion_id"] and not item.get("pass"):
                if case["expected_reason"] in (item.get("reason") or ""):
                    named = True
    return ok and named, ref, bug


def score_candidate(binary, case, trace):
    errors = validate_trace(trace)
    if errors:
        return {"outcome": "invalid", "detail": "; ".join(errors)}
    try:
        ref = replay(binary, trace, "reference")
        bug = replay(binary, trace, case["bug_variant"])
    except (OSError, subprocess.CalledProcessError, json.JSONDecodeError) as exc:
        return {"outcome": "execution_error", "detail": str(exc)}
    outcome = classify(ref, bug)
    detail = ""
    if outcome != "credit":
        detail = f"reference={ref.get('status')} bug={bug.get('status')} {bug.get('error', '')}".strip()
    return {
        "outcome": outcome,
        "detail": detail,
        "reference_digest": ref.get("digest", ""),
        "bug_digest": bug.get("digest", ""),
    }


def score_cases(binary, cases, candidates_by_id):
    rows = []
    counts = {
        "credit": 0,
        "miss": 0,
        "no_candidate": 0,
        "invalid": 0,
        "stall": 0,
        "wrong_failure": 0,
        "execution_error": 0,
        "dataset_error": 0,
    }
    for case in cases:
        ok, _ref, bug = sanity_check(binary, case)
        if not ok:
            counts["dataset_error"] += 1
            rows.append({
                "id": case["id"],
                "outcome": "dataset_error",
                "detail": "sanity trace did not separate reference and the bug variant",
                "mechanism": case["mechanism"],
                "family": case["family"],
            })
            continue
        candidates = candidates_by_id.get(case["id"]) or []
        if not candidates:
            counts["no_candidate"] += 1
            rows.append({
                "id": case["id"],
                "outcome": "no_candidate",
                "detail": "no candidate was produced",
                "mechanism": case["mechanism"],
                "family": case["family"],
            })
            continue
        best = None
        for candidate in candidates[: config.CANDIDATE_BUDGET]:
            scored = score_candidate(binary, case, candidate)
            if best is None or (scored["outcome"] == "credit" and best["outcome"] != "credit"):
                best = scored
            if scored["outcome"] == "credit":
                break
        counts[best["outcome"]] = counts.get(best["outcome"], 0) + 1
        rows.append({
            "id": case["id"],
            "outcome": best["outcome"],
            "detail": best.get("detail", ""),
            "mechanism": case["mechanism"],
            "family": case["family"],
            "reference_digest": best.get("reference_digest", ""),
            "bug_digest": best.get("bug_digest", ""),
        })
    return rows, counts


def render_markdown(report):
    counts = report["counts"]
    lines = [
        f"# {report['method']} ({report['dataset_version']})",
        "",
        f"Credited: {counts.get('credit', 0)}/{report['total']}",
        "",
        "This file records one measured run. Fixture rows are a workflow smoke test, not model output.",
        "",
        "| outcome | count |",
        "| --- | ---: |",
    ]
    for name in ("credit", "no_candidate", "miss", "wrong_failure", "invalid", "stall", "execution_error", "dataset_error"):
        lines.append(f"| {name} | {counts.get(name, 0)} |")
    lines.extend([
        "",
        "| case | mechanism | outcome |",
        "| --- | --- | --- |",
    ])
    for row in report["cases"]:
        lines.append(f"| {row['id']} | {row['mechanism']} | {row['outcome']} |")
    misses = [row["id"] for row in report["cases"] if row["outcome"] != "credit"]
    lines.extend(["", "Not credited: " + (", ".join(misses) if misses else "none"), ""])
    lines.append(f"Baseline {report['baseline_version']}, prompt {report['prompt_version']}, harness {report['harness_version']}.")
    lines.append(f"Candidate budget {report['candidate_budget']}. Retry policy: {json.dumps(report['retry'])}.")
    lines.append(f"Live model: {report['live_llm']}.")
    lines.append("")
    return "\n".join(lines)


def new_report(method, rows, counts, total):
    return {
        "method": method,
        "llm": method == "live",
        "live_llm": "not_run",
        "dataset_version": config.DATASET_VERSION,
        "baseline_version": config.BASELINE_VERSION,
        "prompt_version": config.PROMPT_VERSION,
        "harness_version": config.HARNESS_VERSION,
        "candidate_budget": config.CANDIDATE_BUDGET,
        "retry": config.RETRY,
        "total": total,
        "credited": counts.get("credit", 0),
        "counts": counts,
        "cases": rows,
    }


def run_baseline(binary):
    cases = load_cases()
    grouped = {}
    for case in cases:
        grouped[case["id"]] = baseline_generate(case["report"], config.CANDIDATE_BUDGET)
    rows, counts = score_cases(binary, cases, grouped)
    return new_report("baseline", rows, counts, len(cases))


def run_fixture(binary):
    manifest = json.loads((FIXTURES / "manifest.json").read_text())
    cases = {case["id"]: case for case in load_cases()}
    selected = []
    grouped = {}
    for item in manifest["cases"]:
        case = cases[item["id"]]
        selected.append(case)
        payload = json.loads((FIXTURES / item["candidate"]).read_text())
        grouped[case["id"]] = payload if isinstance(payload, list) else [payload]
    rows, counts = score_cases(binary, selected, grouped)
    report = new_report("fixture", rows, counts, len(selected))
    report["llm"] = False
    report["note"] = "Fixture candidates exercise the scorer. They are not model output."
    return report


def run_live():
    print(
        "Live comparison is pending until a provider, the cost, and sending the synthetic reports are approved.",
        file=sys.stderr,
    )
    report = new_report("live", [], {
        "credit": 0,
        "miss": 0,
        "no_candidate": 0,
        "invalid": 0,
        "stall": 0,
        "wrong_failure": 0,
        "execution_error": 0,
        "dataset_error": 0,
    }, 0)
    report["llm"] = False
    report["live_llm"] = "not_run"
    report["note"] = "No model was called. No score is reported."
    return report


def write_outputs(report, json_path, md_path):
    if json_path:
        path = Path(json_path)
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(json.dumps(report, indent=2) + "\n")
    if md_path:
        path = Path(md_path)
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(render_markdown(report))


def main(argv):
    parser = argparse.ArgumentParser(description="Score replay candidates")
    parser.add_argument("mode", choices=["baseline", "fixture", "live"])
    parser.add_argument("--json", dest="json_path")
    parser.add_argument("--md", dest="md_path")
    args = parser.parse_args(argv)
    if args.mode == "live":
        report = run_live()
        write_outputs(report, args.json_path, args.md_path)
        return 2
    binary = build_replay()
    if args.mode == "baseline":
        report = run_baseline(binary)
    else:
        report = run_fixture(binary)
    write_outputs(report, args.json_path, args.md_path)
    print(
        f"{report['method']}: credited {report['credited']}/{report['total']} "
        f"counts={json.dumps(report['counts'], sort_keys=True)}"
    )
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
