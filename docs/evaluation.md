# Evaluation

Numbers in this file come from the commands below, run in this repository on Go 1.22.2 (`go version go1.22.2 linux/amd64`) and Python 3.12.3. Replay version is 0.1.0.

## Paired regression

Build the binary, then run the manifest ten times on both variants:

```bash
go build -o bin/replay ./cmd/replay
./bin/replay suite --manifest testdata/manifest.json --repeat 10 --json results/suite.json
```

A pair counts only when that repeat passes the behavioral check and every repeat of the case produced the same reference digest and the same bug digest. A divergent digest zeroes the case. The behavioral check requires reference exit 0, bug exit 1, the named assertion failed, and the reason containing the expected substring. Invalid input, a stall, a tool error, and a bug run that passes are not detections.

Recorded command, from `results/suite.json`:

```text
bin/replay suite --manifest testdata/manifest.json --repeat 10 --json results/suite.json
```

Tool versions recorded in that file: replay 0.1.0, Go go1.22.2, Python 3.12.3.

| | |
| --- | ---: |
| cases | 12 |
| repeats | 10 |
| pairs total | 120 |
| pairs behavioral and repeatable | 120 |

Each of the 12 cases counted 10/10, with `digests_stable` true. Digests for repeat 1 match repeats 2 through 10 in `results/suite.json`.

Unit coverage of the same rule, with repeat 2, is `go test ./internal/suite/`. That test loads `testdata/manifest.json` and requires 24/24.

## Held-out baseline

The dataset is `experiments/heldout/cases.json` (`heldout-v1`, 20 cases). Each case has a report string. `experiments/baseline.py` (`baseline-v1`) receives that string and a budget of 1. It does not read `experiments/heldout/sanity/`, the bug variant, or the expected reason. There is no baseline retry.

```bash
python3 -m experiments baseline --json experiments/results/baseline.json --md experiments/results/baseline.md
```

Credit requires a candidate assertion (not an `inv-*` invariant) to fail on the bug variant with exit 1, and the reference variant to exit 0. A missing candidate is `no_candidate`. A candidate that fails to parse is `invalid`. A step-bound is `stall`. A reference failure, or a bug failure that is only an invariant, is `wrong_failure`.

| outcome | count |
| --- | ---: |
| credit | 12 |
| no_candidate | 8 |
| miss | 0 |
| wrong_failure | 0 |
| invalid | 0 |
| stall | 0 |
| execution_error | 0 |
| dataset_error | 0 |

Credited: h01–h12. No candidate: h13–h20. Prompt version `prompt-v1` and harness version `harness-v1` are recorded on the report and were not sent anywhere.

## Fixture smoke test

```bash
python3 -m experiments fixture --json experiments/results/fixture.json --md experiments/results/fixture.md
```

`experiments/fixtures/manifest.json` points at three stored traces, h04, h10, and h12. The scorer credited 3/3. The report sets `llm` to false. These traces exercise the scorer. They are not model output.

## Live comparison

```bash
python3 -m experiments live
```

This command prints that comparison is pending and writes a report with `live_llm` set to `not_run`, `llm` false, and credited 0 of 0. It does not call a model. No live score exists.

Retry policy recorded by the harness: baseline 0, live 1, fixture 0. The live retry is unused because live mode does not call a provider.
