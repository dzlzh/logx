# logx

[![Go 1.21+](https://img.shields.io/badge/Go-1.21%2B-00ADD8)](go.mod)
[![MIT 许可证](https://img.shields.io/badge/License-MIT-blue)](LICENSE)
[![CI](https://github.com/dzlzh/logx/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/dzlzh/logx/actions/workflows/ci.yml)

[English](README.md) · [更新日志](CHANGELOG.md) · [贡献指南](CONTRIBUTING.md)

`logx` 为 Go 1.21 及以上版本的应用提供标准的 `*slog.Logger`，可选用 zap 或原生 `log/slog` 后端。使用零值配置时，默认由 zap 将 INFO 及以上级别的日志以 JSON 格式写入标准输出。

- 通过上下文传递请求字段，在运行时调整日志级别。
- 在写入前对敏感字段脱敏，对重复消息采样。
- 同时写入多个目标，按大小或日期轮转文件，分别查看各目标的失败情况。

## 安装

在已有 Go 模块中安装[候选版本](CHANGELOG.md)时，请指定完整版本号。可在[仓库标签](https://github.com/dzlzh/logx/tags)中查看已发布的版本。

```bash
go get github.com/dzlzh/logx@v0.1.0-rc.1
```

### Apple Silicon 上的 macOS 26

在 macOS 26.7.3 上，Go 1.21.13 默认启用 cgo 时可以编译快速开始示例，但程序启动时 `dyld` 报错 `missing LC_UUID load command`。只导入标准库 `net` 的程序也复现了这个问题。Go 1.25.5 使用默认设置通过了验证。

如果使用 Go 1.21.13，请安装 Xcode Command Line Tools，并在构建应用和运行测试时使用系统链接器。

```bash
go build -ldflags=-linkmode=external .
go test -ldflags=-linkmode=external ./...
```

运行快速开始示例时可使用 `go run -ldflags=-linkmode=external .`。在 [Apple Silicon 原生验证](CONTRIBUTING.md#verifying-a-release-on-apple-silicon)中，设置 `CGO_ENABLED=0` 也通过了测试。仅当应用和依赖都不需要 cgo 时，才考虑使用此设置。

## 快速开始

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

`logx.MustNew(cfg)` 在初始化失败时会 panic。两个构造函数都保留现有的全局 Logger。需要全局注册时，由应用调用 `slog.SetDefault(rt.Logger())`，并在需要时自行恢复。

```go
rt.SetLevel(slog.LevelDebug)
ctx = logx.WithContext(ctx, rt.Logger().With("component", "checkout"))
logx.FromContext(ctx).DebugContext(ctx, "checking stock")
```

`rt.Level()` 返回当前最低级别。派生的 Logger 共享动态级别和采样计数。Context 中没有 Logger 时，`FromContext` 返回 `slog.Default()`。请在日志调用时传入对应的 Context，才能写入 `WithAttrs` 追加的字段。

### 试用本地源码

要在独立模块中试用本地改动，请在 `logx` 的同级新建一个目录，将[快速开始](#快速开始)中的代码保存为该目录中的 `main.go`，然后在新目录中执行以下命令。

```bash
go mod init example.com/logx-demo
go mod edit -replace=github.com/dzlzh/logx=../logx
go mod tidy
go run .
```

## 运行订单示例

[订单应用](examples/orders/main.go) 是独立的 Go 模块，通过本地 `replace` 引用当前仓库。示例使用 `httptest` 将两个请求交给同一个 HTTP 处理函数，无需监听端口。在仓库根目录执行以下命令。

```bash
cd examples/orders
go run . -backend=zap
go run . -backend=native -log=native.log
go test -mod=readonly -count=1 ./...
```

每次运行都会向标准输出写入 3 条 JSON 日志，并将相同内容追加到日志文件。默认后端为 `zap`，默认文件为 `orders.log`。处理函数通过上下文传递 Logger 和请求 ID。示例中的模拟字段 `token` 和 `password` 均显示为 `[REDACTED]`。

| 请求 | HTTP 状态码 | 预期日志及顺序 |
| --- | --- | --- |
| `req-1`，订单号为 `ord-1` | 201 | INFO `order created` |
| 调用 `SetLevel(slog.LevelDebug)` 后发送的 `req-2`，缺少订单号 | 400 | DEBUG `validating order`，ERROR `order rejected` |

第二个请求的 400 响应符合预期。两个请求结束后，示例调用 `Close()`，再将最终统计写入标准错误。正常运行时会看到以下结果。

```text
stdout writes=3 failures=0 maintenance_failures=0
file writes=3 failures=0 maintenance_failures=0
```

## 配置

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

- `zap` 和 `native` 均支持 `json` 和 `text`，zap 还接受 `console`。两个后端均按原始 `slog.Level` 过滤，支持低于 DEBUG 的自定义级别。级别名称、时间戳和时长的编码方式可能不同。
- `Outputs` 为空或某个输出未指定类型时，默认使用 `stdout`。其他选项包括 `stderr` 和需要指定路径的 `file`。每条日志只编码一次，按配置顺序同步写入各个目标。某个目标写入缓慢时，调用方也会等待。
- 文件默认按 100 MiB 轮转，最多保留 7 个备份，保留时间为 30 天。`MaxBackups` 或 `MaxAge` 为负数时取消相应限制。压缩和按天轮转默认关闭。按天轮转在本地跨天后的首次写入时触发，重启后首次写入前一天的日志文件也会触发轮转。

### 文件轮转和路径管理

每个日志文件只应由一个写入方管理。创建目录前，logx 会检查全部输出路径，遇到软链接时先解析其目标，再处理后续的 `..`。文件输出只支持普通文件。同一个 Runtime 内，重复路径、指向同一文件的已有软硬链接，以及把另一个日志文件当作父目录的配置都会被拒绝。`OutputStats.Path` 保留配置中的原始路径。

**升级时请检查备份文件名是否冲突。** 即使关闭压缩，同一个 Runtime 也会拒绝可能管理同一份备份的配置。例如，同一目录中的 `app` 和 `app.gz` 都可能生成或清理 `app-<时间戳>.gz`。可修改其中一个文件名或分目录存放。`app.log` 和 `app.log.gz` 可以共存。不同 Runtime 或进程之间需由应用保证日志和备份各自独立。

首次写入时以追加方式打开文件。新文件默认权限为 `0600`，轮转时保留原文件的权限。单条记录超过 `MaxSize` 时，该目标写入失败。大小和日期在同一次写入时触发轮转只会生成一份备份。

**新备份文件名使用 UTC 时间**，例如 `app-2026-11-01T06-00-00.000Z.log`。按天轮转仍以本地午夜为准。按文件名匹配日志的采集脚本需同时识别新增的 `Z` 后缀、旧版的本地时间格式（如 `app-2026-11-01T01-00-00.000.log`）及其 `.gz` 压缩版。已有备份无需改名。

时钟回拨时，旧文件名中的本地时间可能对应两个时刻。文件修改时间与其中一个时刻匹配时，logx 会用它判断先后。若无法确认或原文件与压缩版的时间互相矛盾，只有确定备份超过 `MaxAge`，或至少有 `MaxBackups` 份其他备份肯定更新时，才会删除该备份。此时磁盘上的备份数可能暂时超过配置上限。

文件名冲突时按毫秒递增时间戳。首次打开和轮转后，后台任务会按保留规则清理和压缩历史文件。同一份备份的压缩版和原文件只计一次。压缩失败时保留原文件，后续维护时重试。

## 脱敏和采样

默认脱敏字段包括 `password`、`token`、`authorization` 和 `secret`。`RedactKeys` 用于追加字段。键名忽略大小写，按完整名称匹配。匹配的字段或整个分组会替换为 `[REDACTED]`。这项规则适用于绑定字段、上下文字段、嵌套分组和 `WithGroup`。

通过 `slog.Any` 传入的 map、结构体、字节切片和指针等复杂对象默认整体隐藏。可使用 `slog.Group` 或实现 `slog.LogValuer` 明确提供允许记录的字段。返回的字段会再次经过脱敏检查。分组最多递归处理 32 层，更深的子树会替换为 `[REDACTED]`，同级其他字段继续保留。

```go
func (u User) LogValue() slog.Value {
    return slog.GroupValue(slog.String("id", u.ID))
}
```

非敏感键下的普通错误仅输出 `Error()` 文本。库不会扫描自由文本，请避免在日志正文和错误消息中包含敏感信息。

`Sampling` 为 nil 时禁用采样。启用后，默认窗口为一秒，按级别和消息正文分别计数，默认保留前 100 条。之后每隔 `Thereafter` 条保留一条。设置为零时，丢弃窗口内剩余的重复记录。例如，`First: 2, Thereafter: 3` 会保留第 1、2、5、8 条，依此类推。负数参数会导致初始化失败。

每个 Runtime 在单个窗口内最多跟踪 `MaxKeys` 个固定长度的键，默认值为 4096。达到上限后，新出现且尚未跟踪的消息会直接放行。窗口到期后的下一条日志触发重置。采样发生在本次日志的字段求值之前。

## 输出状态和关闭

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

`OutputStats()` 返回并发安全的独立快照，按配置顺序列出从零开始的序号、类型、路径、成功次数、失败次数、最近一次错误及其时间。短写也计为失败。某个目标失败后，其他目标仍会尝试写入。后续写入成功时，仍保留最近一次失败信息。

`Failures` 包括同步轮转失败。后台扫描、清理和压缩使用独立的统计字段。每个失败批次只增加一次 `MaintenanceFailures`。`LastMaintenanceError` 和 `LastMaintenanceErrorAt` 分别保存最近失败批次的错误及时间，恢复后仍可查询。

**关闭行为已调整。** `Close()` 等待已经进入后端的记录完成。关闭时仍在求值的记录会被丢弃，因此 `LogValue()` 或 `Error()` 回调可以安全地关闭当前 Runtime。需要确保日志全部写入时，应先等待业务代码完成日志调用，再执行 `Close()`。

`Close()` 同步并关闭自有文件，等待后台压缩和清理结束，保留标准输出和标准错误。重复或并发调用返回相同结果，汇总写入、维护、同步和关闭错误。关闭后仍可查询统计快照。请使用独立的输出渠道报告关闭错误。

## 迁移指南

如果使用过早期开发版本，请将导入路径更新为 `github.com/dzlzh/logx`，并根据下表调整调用代码。

| 原用法 | 新用法 |
| --- | --- |
| `New(ctx, cfg)`、`MustNew(ctx, cfg)` | `New(cfg)`、`MustNew(cfg)` |
| `rt.Logger` | `rt.Logger()` |
| `Level: "info"`、`rt.Level.Set(level)` | `Level: slog.LevelInfo`、`rt.SetLevel(level)`、`rt.Level()` |
| `Output: dest` | `Outputs: []logx.OutputConfig{dest}` |
| `Global.SetDefault`、`logx.SetDefault(rt)` | `slog.SetDefault(rt.Logger())` |
| `Redaction.Fields` | `RedactKeys` 追加到默认列表。检查复杂对象是否需要实现 `LogValue`。 |
| `Sampling.Enabled` | 用非空的 `*logx.SamplingConfig` 启用采样。若需沿用原来的采样间隔，显式设置 `Thereafter: 100`。计数按窗口重置。 |
| `rt.Shutdown(ctx)`、`logx.Syncer` | 检查 `rt.Close()` 返回的错误。同步操作由库内部管理。 |

## 测试与验证

[CI 工作流](.github/workflows/ci.yml) 在拉取请求和 `main` 分支更新时，使用 Go 1.21.13 和 1.25.5 在 Linux、macOS、Windows 上分别对根模块和订单示例执行测试和 `go vet`。Linux 还会对两个模块做竞态检测。Go 1.25.5 的 Linux 任务会检查格式，并要求根模块总语句覆盖率至少为 95%。交叉编译通过后，仍需在目标系统上运行测试，才能验证文件系统行为。

```bash
gofmt -l .
go vet ./...
go test -count=1 -coverprofile=coverage.out ./...
go tool cover -func=coverage.out
go test -race -shuffle=on -count=5 ./...
```

常规测试包含模糊测试种子，以及写入、轮转、压缩、清理和关闭期间的模拟故障。长时间检查可在工作流中手动选择 `fuzz`、`soak`、`benchmark` 或 `all`，也可在 Bash 中分开执行。

```bash
go test -run '^$' -fuzz '^FuzzBackupName$' -fuzztime=60s -parallel=2 ./internal/output
go test -run '^$' -fuzz '^FuzzBackupTime$' -fuzztime=60s -parallel=2 ./internal/output
go test -run '^$' -fuzz '^FuzzRedaction$' -fuzztime=60s -parallel=2 .
go test -run '^$' -fuzz '^FuzzSampling$' -fuzztime=60s -parallel=2 .
LOGX_SOAK_DURATION=10m go test -run '^TestRuntimeSoak$' -count=1 -timeout=15m -v
go test -run '^$' -bench=. -benchmem -cpu=1,4,8 -count=5 -timeout=20m ./...
```

压测同时运行两个后端，每个后端有 8 个并发写入协程。每批数据量固定，关闭 Runtime 后核对记录编号、JSON、gzip 完整性和备份保留情况，再创建下一批 Runtime。每 10 秒报告写入数、失败数、堆内存、协程数和 Linux 文件描述符数。其他系统显示 `fds=-1`。快速验证可设置 `LOGX_SOAK_DURATION=10s`，日常测试请保持该变量未设置。

性能对照应使用相同机器、Go 版本和 CPU 参数，避开编译及其他测试。交替运行基线版本和待测版本至少 10 组，对比 `ns/op`、`B/op` 和 `allocs/op`。若耗时中位数上升超过 5%，且 10 组中至少 8 组变慢，再采集性能剖析数据定位原因。

## 贡献与许可

开发检查和[版本策略](CONTRIBUTING.md#version-policy)详见[贡献指南](CONTRIBUTING.md)。本项目采用 [MIT 许可证](LICENSE)。
