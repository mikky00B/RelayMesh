# RelayMesh Packaging Templates

These manifests distribute the three static (`CGO_ENABLED=0`) RelayMesh binaries produced by GoReleaser on every `v*` release tag:

- `relayd` — local daemon, MCP server, wake-up supervisor, and embedded Mission Control UI
- `relay-cloud` — optional cloud hub with OAuth 2.1 MCP and Postgres sync
- `relay-conformance` — black-box conformance suite for external stdio JSON-RPC 2.0 adapters

Archive naming matches [`.goreleaser.yaml`](../.goreleaser.yaml):
`relaymesh_<version>_<os>_<arch>.tar.gz` (macOS/Linux) and `relaymesh_<version>_windows_<arch>.zip` (Windows).

## After Tagging a Release (e.g. `v0.1.0`)

1. Wait for the [Release workflow](../.github/workflows/release.yml) to finish uploading archives and `checksums.txt` to GitHub Releases.
2. Download `checksums.txt` from the release page.
3. Update hashes and version strings:
   - **Homebrew tap** (`homebrew/relaymesh.rb`): copy SHA-256 digests for `darwin_arm64`, `darwin_amd64`, `linux_arm64`, and `linux_amd64` into your `homebrew-relaymesh` tap repository.
   - **Scoop bucket** (`scoop/relaymesh.json`): replace the `REPLACE_WITH_SHA256_FROM_CHECKSUMS_TXT` placeholders (subsequent releases can auto-update via `autoupdate.hash.url`).
   - **Winget** (`winget/mikky00B.RelayMesh.yaml`): fill in the uppercase SHA-256 digests for `windows_amd64` and `windows_arm64` and submit to `microsoft/winget-pkgs`.
