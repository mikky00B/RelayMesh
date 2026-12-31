# Contributing to RelayMesh

Thank you for contributing to RelayMesh! We welcome bug reports, adapter plugins, documentation improvements, and pull requests.

## Prerequisites

- **Go 1.26+** (zero CGO — pure-Go SQLite via `modernc.org/sqlite`)
- **Node.js 20+** and `npm` (for Mission Control UI and TypeScript adapter SDK)
- **Python 3.10+** (optional, for testing the Python adapter SDK)

## Local Development Setup

```bash
# 1. Build the embedded Mission Control UI
cd ui && npm ci && npm run typecheck && npm run build && cd ..

# 2. Run Go static checks and full test suite
go vet ./...
go test -count=1 ./...

# 3. Build binaries
go build -o bin/relayd ./cmd/relayd
go build -o bin/relay-cloud ./cmd/relay-cloud
go build -o bin/relay-conformance ./cmd/relay-conformance
```

Note: keep `internal/webui/dist/.gitkeep` intact when building the UI so clean Go builds work even before running Vite.

## Testing External Adapters

Every stdio JSON-RPC 2.0 adapter should pass the 7-check conformance suite:

```bash
./bin/relay-conformance --cmd node --args ./sdks/ts-adapter-sdk/echo-adapter.mjs
./bin/relay-conformance --cmd python3 --args ./sdks/py-adapter-sdk/echo_adapter.py
```

See [docs/WRITING_AN_ADAPTER.md](./docs/WRITING_AN_ADAPTER.md) for the full RPC contract.

## Pull Request Guidelines

- **Keep changes agent-agnostic:** avoid hardcoding personal setups, local paths, or single-vendor assumptions in core routing, UI copy, or documentation.
- **Preserve deterministic safety:** do not weaken trust tiers (`T0`/`T1`/`T2`), taint propagation, fencing tokens, or workspace authorization checks.
- **Zero secrets or personal info:** never commit `.env` files, API keys, database files, build outputs, or personal hostnames/paths.
- **Additive schema changes:** when modifying SQLite tables, add idempotent `PRAGMA table_info` + `ALTER TABLE` migrations inside `internal/store/sqlite`.
- **Small, focused commits:** include unit tests for new behavior and run `go vet ./... && go test -count=1 ./...` plus `npm run typecheck && npm run build` before opening a PR.

## License

By contributing, you agree that your contributions will be licensed under the [Apache License 2.0](./LICENSE).
