# Deterministic Failure Replay for a Paxos Key-Value Store

In-process simulator of a three-replica Paxos key-value log. A versioned JSON trace drives delivery, drops, duplicates, retries, and restarts. Replay it on a reference implementation or a named bug variant.

```bash
go run ./cmd/replay replay --trace <path> --variant reference
```
