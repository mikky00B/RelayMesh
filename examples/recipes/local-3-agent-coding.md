# Recipe: Local 3-Agent Coding Loop

Coordinate **Google Antigravity** (architect), **Codex** (builder in an isolated Git worktree), and **ZCode** (cross-model reviewer) locally on one repository with zero file collisions.

## 1. Start the Local Daemon & Supervisor

```bash
./bin/relayd serve --supervise --repo /path/to/your-repo --workspace demo --addr 127.0.0.1:4310
```

Open Mission Control at `http://127.0.0.1:4310/`.

## 2. Wire Local MCP (`stdio`) Into Each Agent

Add `relayd mcp` to each client's MCP configuration (logs stay on `stderr`; `stdout` is pure JSON-RPC):

```json
{
  "mcpServers": {
    "relaymesh": {
      "command": "/path/to/bin/relayd",
      "args": ["mcp"]
    }
  }
}
```

Confirm local CLI drivers are detected:

```bash
./bin/relayd adapter probe
```

## 3. Execute the MCP Tool Flow

1. **Antigravity (Architect)** publishes the spec artifact and creates the DAG task:
   - `artifact_patch` → creates `spec@v1` with acceptance criteria.
   - `task_create` → title `"Implement rate limiter"`, `contract.goal`, `contract.acceptance_criteria`, `depends_on: []`.
2. **Codex (Builder)** pulls only its bounded delta, claims the task, and edits inside `.relaymesh/worktrees/<task_id>-codex/`:
   - `workspace_brief` → returns the contract, pinned decisions, `spec@v1`, and unread delta.
   - `task_claim` → atomically acquires a task lease + monotonic fencing token.
   - `artifact_patch` → writes `patch@v1` (with `sha256` integrity hash).
   - `handoff_request` → delegates review to `zcode` (checked against `max_hops`, `max_turns`, and ping-pong detectors).
3. **ZCode (Cross-Model Reviewer)** reads the Scoped Brief + diff and posts a review artifact:
   - `workspace_brief` → strictly the delta since ZCode's last cursor.
   - `artifact_patch` → records `review@v1`.
4. **Human Gate Resolution (if triggered)** — if a privileged boundary or deadlock triggers a gate, inspect and resolve from CLI or UI:

```bash
./bin/relayd gate list --workspace demo --status open
./bin/relayd gate resolve <gate_id> --workspace demo --decision approve --note "tests and diff verified"
```
