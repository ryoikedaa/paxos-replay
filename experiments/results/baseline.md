# baseline (heldout-v1)

Credited: 12/20

This file records one measured run. Fixture rows are a workflow smoke test, not model output.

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

| case | mechanism | outcome |
| --- | --- | --- |
| h01 | forget_accepted | credit |
| h02 | forget_accepted | credit |
| h03 | quorum_of_one | credit |
| h04 | reexecute_retry | credit |
| h05 | reexecute_inflight | credit |
| h06 | mismatch_executes | credit |
| h07 | apply_out_of_order | credit |
| h08 | volatile_accepts | credit |
| h09 | stale_read | credit |
| h10 | double_apply | credit |
| h11 | accept_lower_ballot | credit |
| h12 | dedup_ignores_client | credit |
| h13 | reexecute_retry | no_candidate |
| h14 | mismatch_executes | no_candidate |
| h15 | stale_read | no_candidate |
| h16 | double_apply | no_candidate |
| h17 | forget_accepted | no_candidate |
| h18 | quorum_of_one | no_candidate |
| h19 | volatile_accepts | no_candidate |
| h20 | apply_out_of_order | no_candidate |

Not credited: h13, h14, h15, h16, h17, h18, h19, h20

Baseline baseline-v1, prompt prompt-v1, harness harness-v1.
Candidate budget 1. Retry policy: {"baseline": 0, "llm_live": 1, "llm_fixture": 0}.
Live model: not_run.
