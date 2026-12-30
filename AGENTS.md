# AGENTS.md

## Project Rules

- The public API is the root package `logx`.
- Application-facing logging must use Go's standard `log/slog` package.
- Do not expose zap types from the root package API.
- Keep zap and native slog backend details private unless a future requirement explicitly calls for a public extension API.
- Preserve `go 1.21` compatibility.
- Run `gofmt` and `go test ./...` before reporting implementation completion.
