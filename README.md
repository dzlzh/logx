# logx

[![Go 1.21+](https://img.shields.io/badge/Go-1.21%2B-00ADD8)](go.mod)
[![License MIT](https://img.shields.io/badge/License-MIT-blue)](LICENSE)
[![CI](https://github.com/dzlzh/logx/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/dzlzh/logx/actions/workflows/ci.yml)

[简体中文](README.zh-CN.md) · [Changelog](CHANGELOG.md) · [Contributing](CONTRIBUTING.md)

`logx` gives Go 1.21+ applications a standard `*slog.Logger` backed by zap or native `log/slog`. The zero configuration uses zap to write JSON at INFO and above to stdout.

- Attach request fields through context and change the logging level at runtime.
- Redact sensitive fields and sample repeated messages before writing.
- Write to multiple destinations, rotate files and inspect failures per output.

## Installation

To install the [release candidate](CHANGELOG.md) in an existing Go module, pin the exact version. Check the [repository tags](https://github.com/dzlzh/logx/tags) for availability.

```bash
go get github.com/dzlzh/logx@v0.1.0-rc.1
```

### macOS 26 on Apple Silicon

On macOS 26.7.3, the quickstart compiled with Go 1.21.13 and cgo enabled.
At startup, `dyld` reported `missing LC_UUID load command`. A program importing
only `net` reproduced the error. Both ran with the default settings in Go 1.25.5.

If you use Go 1.21.13, install Xcode Command Line Tools and use the system
linker when building your application or running tests.

```bash
go build -ldflags=-linkmode=external .
go test -ldflags=-linkmode=external ./...
```

For the quickstart, use `go run -ldflags=-linkmode=external .`. The
[native release check](CONTRIBUTING.md#verifying-a-release-on-apple-silicon)
also passed with `CGO_ENABLED=0`. Only use that setting if your application
and its dependencies can run without cgo.

## Quickstart

```go
package main

import (
    "context"
    "fmt"
    "log/slog"
    "os"

    "github.com/dzlzh/logx"
)

func main() {
    rt, err := logx.New(logx.Config{Service: "orders", Environment: "prod"})
    if err != nil {
        panic(err)
    }
    defer func() {
        if err := rt.Close(); err != nil {
            fmt.Fprintln(os.Stderr, err)
        }
    }()

    ctx := logx.WithAttrs(context.Background(), slog.String("request_id", "req-1"))
    rt.Logger().InfoContext(ctx, "order created", "order_id", "ord-1")
}
```

`logx.MustNew(cfg)` panics on construction errors. Both constructors leave the global logger alone. To use the runtime globally, call `slog.SetDefault(rt.Logger())`. The application owns that registration and any restoration.

```go
rt.SetLevel(slog.LevelDebug)
ctx = logx.WithContext(ctx, rt.Logger().With("component", "checkout"))
logx.FromContext(ctx).DebugContext(ctx, "checking stock")
```

`rt.Level()` returns the current minimum level. Derived loggers share level changes and sampling counters. `FromContext` falls back to `slog.Default()`. Pass the context to the logging call to include fields added by `WithAttrs`.

### Try a local checkout

To use local changes in a separate module, create a directory alongside `logx`. Save the [quickstart](#quickstart) there as `main.go` and run these commands in that directory.

```bash
go mod init example.com/logx-demo
go mod edit -replace=github.com/dzlzh/logx=../logx
go mod tidy
go run .
```

## Run the orders example

The [orders application](examples/orders/main.go) is a separate Go module. Its local `replace` points to this checkout. It uses `httptest` to send two requests through the same HTTP handler without opening a port. From the repository root, run

```bash
cd examples/orders
go run . -backend=zap
go run . -backend=native -log=native.log
go test -mod=readonly -count=1 ./...
```

Each run writes three JSON records to stdout and appends the same records to the log file. The defaults are `zap` and `orders.log`. The handler passes the logger and request ID through the context. The synthetic `token` and `password` fields appear as `[REDACTED]`.

| Request | HTTP status | Expected log messages in order |
| --- | --- | --- |
| `req-1` with `ord-1` | 201 | INFO `order created` |
| `req-2` without an order ID, after `SetLevel(slog.LevelDebug)` | 400 | DEBUG `validating order`, ERROR `order rejected` |

The 400 response is intentional. After both requests finish, the example calls `Close()` and prints the final output counts to stderr. A successful run reports

```text
stdout writes=3 failures=0 maintenance_failures=0
file writes=3 failures=0 maintenance_failures=0
```

## Configuration

```go
cfg := logx.Config{
    Backend:     "zap",
    Encoding:    "json",
    Level:       slog.LevelInfo,
    Service:     "orders",
    Environment: "prod",
    Outputs: []logx.OutputConfig{
        {Type: "stdout"},
        {
            Type:        "file",
            Path:        "/var/log/orders/app.log",
            MaxSize:     100,
            MaxBackups:  7,
            MaxAge:      30,
            Compress:    true,
            RotateDaily: true,
        },
    },
    RedactKeys: []string{"api_key", "access_token"},
    Sampling: &logx.SamplingConfig{
        Window:     time.Second,
        First:      100,
        Thereafter: 100,
        MaxKeys:    4096,
    },
}
```

- Both `zap` and `native` support `json` and `text`. Zap also accepts `console`. Both filter on the original `slog.Level`, including custom levels below DEBUG. Level labels, timestamps and duration encoding can differ.
- Empty `Outputs` or an empty output type defaults to `stdout`. Other types are `stderr` and `file`. File outputs require a path. Each record is encoded once and written synchronously to every destination in order. A slow write can delay the caller.
- File defaults are 100 MiB, 7 backups and 30 days. Set `MaxBackups` or `MaxAge` to a negative value to remove that limit. Compression and daily rotation default to off. Daily rotation happens on the first write after local midnight, including when reopening a file from a previous day.

### File rotation and ownership

Each file needs a single owner. Before creating directories, logx resolves symbolic links before any following `..` and validates all outputs. File outputs must point to regular files. A runtime rejects duplicate paths, aliases through existing symbolic or hard links and paths that would require another log file to act as a directory. `OutputStats.Path` retains the configured path.

**Check backup names when upgrading.** A runtime rejects outputs that could manage the same backup, even with compression disabled. For example, `app` and `app.gz` in one directory could both claim `app-<timestamp>.gz`. Rename one output or use separate directories. The pair `app.log` and `app.log.gz` is valid. Applications must keep files and backups separate across runtimes and processes.

The first write opens the file for append. New files use mode `0600`. Rotation preserves existing file permissions. A record larger than `MaxSize` fails on that destination. Size and date triggers on the same write produce one backup.

**New backup names use UTC**, for example `app-2026-11-01T06-00-00.000Z.log`. Daily rotation still follows local midnight. Update collectors that match timestamps to accept the new `Z` suffix and legacy local names such as `app-2026-11-01T01-00-00.000.log`, including their `.gz` forms. Existing backups need no renaming.

During a clock rollback a legacy timestamp can represent two instants in the local time zone. A matching file modification time can identify the correct instant. If the evidence is missing or conflicting, cleanup keeps the backup until it is certainly older than `MaxAge` or at least `MaxBackups` other backups are definitely newer. This can temporarily leave extra backups on disk.

Rotation advances the timestamp by milliseconds to avoid collisions. Compression and retention run in the background after first open and rotation. Both forms of one backup count once. A failed compression leaves its source intact for a later pass.

## Redaction and sampling

`RedactKeys` adds case-insensitive exact keys to `password`, `token`, `authorization` and `secret`. Matching fields and entire matching groups become `[REDACTED]`. This applies to bound fields, context fields, nested groups and `WithGroup`.

Opaque values such as maps, structs, byte slices and pointers passed to `slog.Any` are hidden by default. Expose selected fields with `slog.Group` or `slog.LogValuer`. Resolved fields go through the same checks. Group traversal is limited to 32 levels. Deeper subtrees become `[REDACTED]` while sibling fields are preserved.

```go
func (u User) LogValue() slog.Value {
    return slog.GroupValue(slog.String("id", u.ID))
}
```

For ordinary error fields only the `Error()` text is logged. Keep secrets out of message bodies and error text. The library does not scan free text.

Sampling is disabled when `Sampling` is nil. When configured, the default window is one second. Each level and message pair gets its first 100 occurrences by default. Then `Thereafter: N` keeps every Nth additional occurrence. Zero drops all further occurrences in the window. For example, `First: 2, Thereafter: 3` keeps occurrences 1, 2, 5, 8 and so on. Negative parameters are rejected.

Each runtime tracks up to `MaxKeys` fixed-size keys per window (default 4096). Additional untracked messages pass through. The next record after expiry resets the window. Sampling runs before resolving per-record fields.

## Output health and shutdown

```go
for _, s := range rt.OutputStats() {
    if s.Failures > 0 {
        fmt.Fprintf(os.Stderr, "output %d (%s) failed %d times, last error %v at %v\n",
            s.Index, s.Type, s.Failures, s.LastError, s.LastErrorAt)
    }
    if s.MaintenanceFailures > 0 {
        fmt.Fprintf(os.Stderr, "output %d had %d failed maintenance runs, last error %v at %v\n",
            s.Index, s.MaintenanceFailures, s.LastMaintenanceError, s.LastMaintenanceErrorAt)
    }
}
```

`OutputStats()` returns a concurrent-safe snapshot in configuration order. Each entry includes the zero-based index, type, path, successful writes, failed writes and the most recent failure with its timestamp. Short writes count as failures. Later destinations are still attempted, and later successes preserve the failure history.

`Failures` includes errors during synchronous rotation. Background scans, cleanup and compression have separate counters. Each failed batch increments `MaintenanceFailures` once. `LastMaintenanceError` and `LastMaintenanceErrorAt` retain the most recent failed batch and its timestamp, even after recovery.

**Shutdown behavior has changed.** `Close()` waits for records already admitted to the backend. It can return while a field is still being evaluated. Such records are discarded, so a `LogValue()` or `Error()` callback can close the same runtime safely. To deliver all pending records, finish application logging before calling `Close()`.

`Close()` syncs and closes owned files, waits for compression and cleanup to finish, and leaves stdout and stderr open. Repeated and concurrent calls return the same result, including write, maintenance, sync and close errors. Stats remain available after shutdown. Report close errors through an independent destination.

## Migration

If you used an earlier development snapshot, update imports to `github.com/dzlzh/logx` and adjust callers for the following API changes.

| Previous use | New use |
| --- | --- |
| `New(ctx, cfg)`, `MustNew(ctx, cfg)` | `New(cfg)`, `MustNew(cfg)` |
| `rt.Logger` | `rt.Logger()` |
| `Level: "info"`, `rt.Level.Set(level)` | `Level: slog.LevelInfo`, `rt.SetLevel(level)`, `rt.Level()` |
| `Output: dest` | `Outputs: []logx.OutputConfig{dest}` |
| `Global.SetDefault`, `logx.SetDefault(rt)` | `slog.SetDefault(rt.Logger())` |
| `Redaction.Fields` | `RedactKeys` extends the built-in keys. Review complex values for use of `LogValue`. |
| `Sampling.Enabled` | Use a non-nil `*logx.SamplingConfig` to enable sampling. Set `Thereafter: 100` explicitly for the old interval. Counts now reset per window. |
| `rt.Shutdown(ctx)`, `logx.Syncer` | Check `rt.Close()` for errors. Sync is internal. |

## Testing

[CI](.github/workflows/ci.yml) runs tests and `go vet` separately for the root module and the orders example on Linux, macOS and Windows with Go 1.21.13 and 1.25.5 for pull requests and pushes to `main`. Linux also checks both modules for races. The Go 1.25.5 Linux job enforces formatting and at least 95% statement coverage across the root module. A cross-compiled test binary still needs to run on the target OS to verify filesystem behavior.

```bash
gofmt -l .
go vet ./...
go test -count=1 -coverprofile=coverage.out ./...
go tool cover -func=coverage.out
go test -race -shuffle=on -count=5 ./...
```

Normal tests include fuzz seeds and simulated failures during writes, rotation, compression, cleanup and shutdown. Run extended checks manually with the workflow's `fuzz`, `soak`, `benchmark` or `all` option, or run these commands separately in Bash.

```bash
go test -run '^$' -fuzz '^FuzzBackupName$' -fuzztime=60s -parallel=2 ./internal/output
go test -run '^$' -fuzz '^FuzzBackupTime$' -fuzztime=60s -parallel=2 ./internal/output
go test -run '^$' -fuzz '^FuzzRedaction$' -fuzztime=60s -parallel=2 .
go test -run '^$' -fuzz '^FuzzSampling$' -fuzztime=60s -parallel=2 .
LOGX_SOAK_DURATION=10m go test -run '^TestRuntimeSoak$' -count=1 -timeout=15m -v
go test -run '^$' -bench=. -benchmem -cpu=1,4,8 -count=5 -timeout=20m ./...
```

The soak test runs eight writers per backend concurrently, checks record IDs, JSON, gzip integrity and retention, then closes and recreates both runtimes in bounded batches. It reports writes, failures, live heap, goroutines and Linux file descriptors every ten seconds. Other platforms report `fds=-1`. Set `LOGX_SOAK_DURATION=10s` for a quick check and leave it unset during ordinary tests.

For performance comparisons, use the same machine, Go version and CPU settings. Run builds and other checks separately. Alternate the baseline and candidate for at least ten pairs and compare `ns/op`, `B/op` and `allocs/op`. Profile a slowdown if the median exceeds 5% and at least eight of ten pairs agree.

## Contributing and license

See the [contribution guide](CONTRIBUTING.md) for development checks and the [version policy](CONTRIBUTING.md#version-policy). This project uses the [MIT License](LICENSE).
