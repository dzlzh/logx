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
- On macOS, the Go 1.21 job uses the system linker. To reproduce it, run
  `go test -ldflags=-linkmode=external ./...` in each module. See
  [Verifying a release on Apple Silicon](#verifying-a-release-on-apple-silicon)
  for the separate native check.
- See [Testing](README.md#testing) for coverage commands and the optional
  fuzz, soak and benchmark suites. Include comparable before and after
  results for changes that affect logging performance.

## Verifying a release on Apple Silicon

Use a native arm64 shell on macOS 26 with Xcode Command Line Tools installed.
From the repository root, run the following command twice, first with Go
1.25.5 on `PATH` and then with Go 1.21.13.

```bash
bash scripts/check-macos-arm64.sh v0.1.0
```

The script exports the locally available tag into a temporary directory and
checks both modules. It also installs the published version from
`proxy.golang.org` in a fresh consumer module with no workspace or `replace`.
It compares the two README quickstarts, runs their shared example and tests
a control program importing only `net`. Each binary reports its Mach-O
`LC_UUID` status and exit code.

Go 1.25.5 must pass with default settings. Go 1.21 also runs with the system
linker and, as a diagnostic, with cgo disabled. Only the Go 1.21.13 default
build can report `KNOWN_LC_UUID` for the specific loader abort. The system
linker must still pass every check. A `FAIL` makes the script exit nonzero.
Record both runs with the tag, commit, macOS version and Go versions.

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

The first release is [v0.1.0](CHANGELOG.md#v010). Before publishing a
release, verify the candidate on all three CI platforms and install its
exact tag in a clean consumer module without a local `replace` or Go
workspace. After publishing, repeat the installation with the final tag.
Keep published tags unchanged and use a new version for fixes.

- Patch releases in the `v0.1.x` series contain backward-compatible fixes.
- New features and documented interface changes go into the next minor
  release, starting with `v0.2.0`. Include migration notes for breaking changes.
- `v1.0.0` marks the commitment to a stable public API.
