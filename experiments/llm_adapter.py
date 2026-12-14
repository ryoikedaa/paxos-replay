"""Live model adapter.

The harness does not call this. A run that asks for live mode stops before
any report text is sent anywhere.
"""


def propose(report, budget, retry):
    raise RuntimeError(
        "Live comparison is pending until a provider, the cost, and sending the synthetic reports are approved."
    )
