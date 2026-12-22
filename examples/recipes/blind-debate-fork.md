# Recipe: Blind Debate & Time-Travel Replay Forks

Use **Debate** and **Replay** forks to avoid sycophantic single-model review or recover cleanly from a bad branch without corrupting workspace history.

## 1. Blind Parallel Debate Fork (`mode: "debate"`)

When a task is ambiguous or high-stakes (e.g., architecture design or security-sensitive refactor):

1. Open Mission Control at `http://127.0.0.1:4310/`.
2. Select the target task node in the **Task DAG**.
3. Trigger a **Debate Fork** targeting two or more independent agents (for example `codex` and `zcode`).
4. Each branch executes blindly on an isolated child task (`task.forked`, `mode: "debate"`) inheriting the parent's `taint_lineage` — neither agent sees the other's output.
5. Open the **Artifact Diff Viewer** to compare each branch's `patch@v1` side-by-side and approve the winner.

## 2. Time-Travel Replay Fork (`mode: "replay"`)

When a task drifted off course at sequence `seq`:

1. Open the **Time-Travel Event Log Scrubber** in Mission Control.
2. Scrub back to the last clean `seq` before the regression.
3. Click **Fork / Replay** (`task.forked`, `mode: "replay"`) to branch a fresh task state from that point while keeping the full immutable audit log intact.
4. Resume execution with updated instructions or a different adapter.
