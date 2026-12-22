# Contributing to RelayMesh

Thank you for contributing to RelayMesh!

## Prerequisites

- **Go 1.26+** (pure Go, zero CGO required)
- **Node.js 20+** and **npm** (for `ui/` and `sdks/ts-adapter-sdk/`)
- **Python 3.10+** (optional, for `sdks/py-adapter-sdk/` and conformance tests)

## Local Development

```bash
# 1. Build the embedded Mission Control UI
cd ui && npm ci && npm run typecheck && npm run build && cd ..

# 2. Run Go vet & tests
go vet ./...
go test -count=1 ./...

# 3. Build all three binaries
go build -o bin/relayd ./cmd/relayd
go build -o bin/relay-cloud ./cmd/relay-cloud
go build -o bin/relay-conformance ./cmd/relay-conformance
```

> **Note:** `ui/vite.config.ts` clears `internal/webui/dist/` on build. Make sure `internal/webui/dist/.gitkeep` remains present so fresh clones compile `//go:embed all:dist` cleanly.

## Conventions

- **Deterministic policy in Go:** Safety gates, taint rules, spend caps, and circuit breakers belong in `internal/core/` and `internal/security/` — never only in LLM prompts.
- **Zero CGO:** Keep `relayd`, `relay-cloud`, and `relay-conformance` static (`CGO_ENABLED=0`) for single-binary cross-compilation.
- **Clean stdio:** Never write logs to `stdout` in `relayd mcp` or stdio adapters. Write diagnostics to `stderr`.
- **Adapters:** Any new external adapter must pass all 7 checks in `relay-conformance`.

## Pull Requests

1. Keep PRs focused and well-scoped.
2. Add or update unit/integration tests for behavior changes.
3. Verify `go vet ./...`, `go test -count=1 ./...`, and (if editing `ui/`) `npm run typecheck && npm run build` pass before opening a PR.
4. RelayMesh uses Conventional Commits (`feat:`, `fix:`, `docs:`, `chore:`) to keep GoReleaser changelogs clean.

## License

By contributing, you agree that your contributions will be licensed under the [Apache License 2.0](./LICENSE).
