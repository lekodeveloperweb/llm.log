# llm.log — Agent Guide

## Run commands

```
make test          # go test ./...
make lint          # go vet ./...
make build         # go build -ldflags … -o llm-log ./cmd/llm-log
make dev-ui        # go run … ./cmd/llm-log ui --dev  (embeds web/dev)
make build-ui      # cd web && npm ci && npm run build, then go build
```

Pre-commit hook runs `gofmt -s` → `go vet` → `go test` (changed packages only). Run `make setup-hooks` if new clone.

## Structure

| Directory                 | Purpose                                                                            |
| ------------------------- | ---------------------------------------------------------------------------------- |
| `cmd/llm-log/`            | Entry point — calls `cli.Execute()`                                                |
| `internal/cli/`           | Cobra commands (root, daemon, ui, etc.)                                            |
| `internal/proxy/`         | MITM proxy (goproxy). Listener at `127.0.0.1:9922`                                 |
| `internal/provider/`      | Provider registrations (`init()` + `Register()`). One file per provider.           |
| `internal/provider/wire/` | Shared API-format parsers (Chat Completions, Responses, Anthropic Messages)        |
| `internal/storage/`       | SQLite Store interface. `~/.llm.log/` data dir.                                    |
| `internal/dashboard/`     | TUI dashboard (Bubbletea). Separate from web UI.                                   |
| `internal/ui/`            | Web-UI HTTP handlers + embedded static files                                       |
| `web/`                    | React + TypeScript + Vite SPA. `package.json` dev commands: `dev`, `build`, `lint` |

## Adding a provider (most common new-code task)

See `docs/extending.md` for full details. Quick rules:

1. OpenAI-compatible provider: one file at `internal/provider/<name>.go` (~13 lines), `init()` calls `Register`. Done.
2. Add test to `TestAllProviders_Registration` in `internal/provider/providers_test.go` and a proxy test for host/path resolution.
3. Update README.md provider table.

Different wire format: implement `wire.Format` interface. See `wire/anthropic_messages.go` as example.

## Go conventions

- **Formatting:** `gofmt -s` (enforced by pre-commit hook). No `gofmt -w` without `-s` — that breaks struct literal formatting.
- **No CGO:** binary builds with `CGO_ENABLED=0`. Never import CGO-only packages.
- **SQLite:** `modernc.org/sqlite` — pure Go, zero CGO dependency.
- **Version injection:** set via ldflags `-X github.com/lanesket/llm.log/internal/cli.Version=…`.
- **Data dir:** `~/.llm.log/` (created via `cli.DataDir()`). Tests that touch it should use `t.TempDir()`.

## Testing

- `go test ./...` runs everything.
- Pre-commit tests only changed packages (`go test -count=1 -timeout=60s ./...` per directory).
- Integration test: `internal/proxy/local_integration_test.go` — starts a real proxy, requires no external deps.
- Wire format tests: `internal/provider/wire/*_test.go` — fast unit tests with JSON/SSE fixtures.
- Provider registration test: `internal/provider/providers_test.go` — verifies every registered provider resolves correctly.

## Build notes

- Web UI assets are embedded into the binary. `make build` rebuilds them first; `make dev-ui` serves them from the dev server.
- `make build-ui` is a full release build (runs `npm ci && npm run build` before `go build`).
- `goreleaser.yml` handles releases: builds darwin/linux amd64/arm64, generates shell completions, creates Homebrew formula. Requires `HOMEBREW_TAP_TOKEN` env var for Homebrew publish.

## Proxy behavior agents should know

- Loopback requests to `/v1/chat/completions` are auto-detected as `local` provider — no registration needed.
- Streaming responses are `tee`'d: client gets data in real-time, proxy accumulates for parsing.
- Responses are parsed as SSE when the `Content-Type` is `text/event-stream` **or** the body sniffs as SSE (starts with `event:`/`data:`). OpenAI `/v1/responses` streams under a generic content type.
- The proxy never blocks requests. Records queue into a buffered channel (512) and flush in batches of 50 / 200ms.
- If the save queue fills, the record is dropped (logged). The batcher retries up to 3 times with exponential backoff.
- New or restarted apps are required to pick up proxy env vars — the proxy isn't system-wide.

## Data paths

| Path                           | Content                                     |
| ------------------------------ | ------------------------------------------- |
| `~/.llm.log/llm-log.db`        | SQLite database (WAL mode)                  |
| `~/.llm.log/ca.pem`            | CA certificate (MITM trust)                 |
| `~/.llm.log/prices.json`       | Cached pricing data                         |
| `~/.llm.log/prices.patch.yaml` | User overrides for local/unsupported models |
| `~/.llm.log/env`               | Shell environment export from `setup`       |
| `~/.llm.log/llm-log.log`       | Proxy log                                   |
| `~/.llm.log/pid`               | Daemon PID file                             |
