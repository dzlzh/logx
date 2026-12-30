package logx_test

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dzlzh/logx"
)

func BenchmarkLog(b *testing.B) {
	benchmarkLog(b, false, []string{"Disabled", "Structured", "Context", "Sampled"})
}

func BenchmarkParallel(b *testing.B) {
	benchmarkLog(b, true, []string{"Structured", "Context", "Sampled", "HighCardinality", "MultiOutput", "FileRotation"})
}

func benchmarkLog(b *testing.B, parallel bool, scenarios []string) {
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		b.Fatal(err)
	}
	defer null.Close()
	for _, backend := range []string{"zap", "native"} {
		for _, scenario := range scenarios {
			b.Run(backend+"/"+scenario, func(b *testing.B) {
				cfg := logx.Config{Backend: backend}
				ctx := context.Background()
				level := slog.LevelInfo
				var messages []string
				kind := "order"
				switch scenario {
				case "Disabled":
					level = slog.LevelDebug
				case "Context":
					ctx = logx.WithAttrs(ctx, slog.String("request_id", "req-1"), slog.String("token", "test"))
				case "Sampled":
					cfg.Sampling = &logx.SamplingConfig{Window: time.Hour, First: 1}
				case "HighCardinality":
					cfg.Sampling = &logx.SamplingConfig{Window: time.Hour, First: 1, MaxKeys: 4096}
					messages = make([]string, 8192)
					for i := range messages {
						messages[i] = "order " + strconv.Itoa(i)
					}
				case "MultiOutput":
					cfg.Outputs = []logx.OutputConfig{{Type: "stdout"}, {Type: "stdout"}}
				case "FileRotation":
					kind = strings.Repeat("x", 256)
					cfg.Outputs = []logx.OutputConfig{{Type: "file", Path: filepath.Join(b.TempDir(), "app.log"), MaxSize: 1, MaxBackups: 2}}
				}

				// Capture the discard file before any parallel workers start.
				stdout := os.Stdout
				os.Stdout = null
				rt, err := logx.New(cfg)
				os.Stdout = stdout
				if err != nil {
					b.Fatal(err)
				}
				logger := rt.Logger()
				logger.LogAttrs(ctx, level, "created", slog.Int("id", 0))
				b.ReportAllocs()
				b.ResetTimer()
				if parallel {
					b.RunParallel(func(pb *testing.PB) {
						i := 0
						msg := "created"
						for pb.Next() {
							if len(messages) > 0 {
								msg = messages[i%len(messages)]
							}
							logger.LogAttrs(ctx, level, msg, slog.Int("id", i), slog.String("kind", kind))
							i++
						}
					})
				} else {
					for i := 0; i < b.N; i++ {
						logger.LogAttrs(ctx, level, "created", slog.Int("id", i), slog.String("kind", kind))
					}
				}
				b.StopTimer()
				if err := rt.Close(); err != nil {
					b.Fatal(err)
				}
			})
		}
	}
}
