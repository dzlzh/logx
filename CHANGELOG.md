# Changelog

## Unreleased

- Documented the [system linker workaround](README.md#macos-26-on-apple-silicon)
  for the Go 1.21.13 `missing LC_UUID` startup error on macOS 26 arm64.
  Added a [native release check](CONTRIBUTING.md#verifying-a-release-on-apple-silicon)
  for both modules and the quickstart installed from the public Go proxy.

## v0.1.0-rc.1

The first release candidate for `github.com/dzlzh/logx` targets Go 1.21 and
later. Follow the [installation guide](README.md#installation) or run the
[orders example](README.md#run-the-orders-example) from a local checkout.

### Features

- Build a standard `*slog.Logger` with either zap or the native Go backend.
  The zero configuration writes JSON at INFO and above to stdout.
- Attach request fields through context, change levels at runtime, redact
  sensitive keys and sample repeated messages within a bounded window.
- Write each encoded record to multiple destinations. Rotate files by size
  or local day, with optional gzip compression and backup retention.
- Inspect per-output write and maintenance failures through `OutputStats()`.
  Repeated calls to `Close()` return the same result.

### Migrating from earlier development snapshots

- Update imports to `github.com/dzlzh/logx`. Use `New(cfg)`, `rt.Logger()`
  and `rt.Close()`. Register a global logger explicitly with `slog.SetDefault`
  only if your application needs one.
- Use `slog.Level`, `Outputs` and `RedactKeys`. A non-nil `Sampling` enables
  sampling. Set `Thereafter: 100` to keep the previous sampling interval.
- Update log collectors to accept UTC backup timestamps with a trailing
  `Z` alongside existing local-time names. Check output paths for overlapping
  backup names. Rotation retries now preserve the original file permissions
  when opening the replacement file initially fails.
- On Windows, paths through short directory names and symbolic links now
  conflict when they refer to the same log file, even before the file exists.

See the [migration table](README.md#migration) for the full API changes.

### Known limitations

- Output writes are synchronous. A slow destination can delay the caller.
  Each log file and its backups need a single owner across runtimes and processes.
- Redaction works on structured fields. Keep sensitive values out of free-form
  messages and error text.
- Wait for application logging to finish before calling `Close()`. Records
  still resolving their fields when shutdown starts can be discarded.

See the [version policy](CONTRIBUTING.md#version-policy) for the path to `v0.1.0`.
