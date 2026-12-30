# Contributing to logx

## Development setup

Use Go 1.21 or later. CI tests Go 1.21.13 and 1.25.5 on Linux, macOS 26 (Intel) and
Windows. The [orders example](examples/orders) has its own module and a
relative `replace` directive that points to the root of this checkout.

Run these commands from the repository root to check both modules. Setting
`GOWORK=off` keeps a surrounding Go workspace from overriding the example's
local dependency.

```bash
export GOWORK=off
gofmt -l .
go vet ./...
go test ./...
(
  cd examples/orders
  go vet -mod=readonly ./...
  go test -mod=readonly -count=1 ./...
)
```

Format changed Go files with `gofmt -w`. The formatting check above should
print no paths. The root module's test command skips the nested example,
so run both sets of tests.

## Testing changes

- For a bug fix, add a regression test that reproduces the failure. For a
  behavior change, exercise the public API with both `zap` and `native`.
- Keep file tests in temporary directories. Finish logging before shutdown
  and check the error from `Close()`.
- Linux CI runs `go test -race -shuffle=on -count=5 ./...` in each module.
  The Go 1.25.5 Linux job requires at least 95% total statement coverage
  in the root module.
- On macOS, the Go 1.21 job uses the system linker to include `LC_UUID`
  in test binaries. To reproduce it locally, run
  `go test -ldflags=-linkmode=external ./...` with Xcode Command Line Tools installed.
- See [Testing](README.md#testing) for coverage commands and the optional
  fuzz, soak and benchmark suites. Include comparable before and after
  results for changes that affect logging performance.

## Pull requests

1. Keep the change focused. Describe the use case or include a minimal
   reproduction for a bug.
2. Preserve Go 1.21 compatibility. Keep the public API in the root `logx`
   package, use `log/slog` for application-facing logging and keep backend
   implementations internal.
3. Update the [English](README.md) and [Chinese](README.zh-CN.md) guides
   together when usage changes. Record user-visible changes and migration
   steps in the [changelog](CHANGELOG.md).
4. Open a pull request against `main`. Summarize the behavior change,
   tests run and any remaining platform limitations.

## Version policy

The first planned release is `v0.1.0`. Start with `v0.1.0-rc.1` and use
`v0.1.0-rc.2` or later candidates if fixes need another round of testing.
Before the final release, verify the candidate on all three CI platforms
and install its exact tag in a clean consumer module without a local
`replace` or Go workspace.

- Patch releases in the `v0.1.x` series contain backward-compatible fixes.
- New features and documented interface changes go into the next minor
  release, starting with `v0.2.0`. Include migration notes for breaking changes.
- `v1.0.0` marks the commitment to a stable public API.
