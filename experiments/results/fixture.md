# fixture (heldout-v1)

Credited: 3/3

This file records one measured run. Fixture rows are a workflow smoke test, not model output.

| outcome | count |
| --- | ---: |
| credit | 3 |
| no_candidate | 0 |
| miss | 0 |
| wrong_failure | 0 |
| invalid | 0 |
| stall | 0 |
| execution_error | 0 |
| dataset_error | 0 |

| case | mechanism | outcome |
| --- | --- | --- |
| h04 | reexecute_retry | credit |
| h10 | double_apply | credit |
| h12 | dedup_ignores_client | credit |

Not credited: none

Baseline baseline-v1, prompt prompt-v1, harness harness-v1.
Candidate budget 1. Retry policy: {"baseline": 0, "llm_live": 1, "llm_fixture": 0}.
Live model: not_run.
