"""Versions and budgets fixed before any scoring run."""

DATASET_VERSION = "heldout-v1"
BASELINE_VERSION = "baseline-v1"
PROMPT_VERSION = "prompt-v1"
HARNESS_VERSION = "harness-v1"
CANDIDATE_BUDGET = 1

# Baseline is deterministic and does not retry.
# Live mode, if it is ever authorized, may retry once when the schema rejects
# the first draft. Fixture mode does not retry and does not call a model.
RETRY = {
    "baseline": 0,
    "llm_live": 1,
    "llm_fixture": 0,
}
