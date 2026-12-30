package logx_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/slogtest"
	"time"

	"github.com/dzlzh/logx"
)

func bothBackends(t *testing.T, test func(*testing.T, string)) {
	t.Helper()
	for _, name := range []string{"zap", "native"} {
		t.Run(name, func(t *testing.T) { test(t, name) })
	}
}

func newFileRuntime(t *testing.T, cfg logx.Config) (*logx.Runtime, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "app.log")
	cfg.Outputs = []logx.OutputConfig{{Type: "file", Path: path}}
	rt, err := logx.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := rt.Close(); err != nil {
			t.Error(err)
		}
	})
	return rt, path
}

func readJSONLines(t *testing.T, path string) []map[string]any {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var records []map[string]any
	decoder := json.NewDecoder(f)
	for {
		var record map[string]any
		err := decoder.Decode(&record)
		if errors.Is(err, io.EOF) {
			return records
		}
		if err != nil {
			t.Fatal(err)
		}
		records = append(records, record)
	}
}

func TestDefaultsAndGlobalRegistration(t *testing.T) {
	old := slog.Default()
	t.Cleanup(func() { slog.SetDefault(old) })
	rt := logx.MustNew(logx.Config{})
	if rt.Level() != slog.LevelInfo || rt.Logger() == nil || slog.Default() != old {
		t.Fatal("unexpected defaults")
	}
	if got := rt.OutputStats(); len(got) != 1 || got[0].Type != "stdout" || got[0].Writes != 0 {
		t.Fatalf("default outputs = %+v", got)
	}
	slog.SetDefault(rt.Logger())
	if logx.FromContext(context.Background()) != rt.Logger() {
		t.Fatal("missing default logger")
	}
	if err := rt.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestNewValidationBeforeIO(t *testing.T) {
	old := slog.Default()
	path := filepath.Join(t.TempDir(), "new", "app.log")
	for _, cfg := range []logx.Config{
		{Backend: "unknown"}, {Backend: "native", Encoding: "csv"},
		{Sampling: &logx.SamplingConfig{First: -1}},
		{Sampling: &logx.SamplingConfig{Window: -1}},
		{Sampling: &logx.SamplingConfig{MaxKeys: -1}},
		{Sampling: &logx.SamplingConfig{Thereafter: -1}},
	} {
		cfg.Outputs = []logx.OutputConfig{{Type: "file", Path: path}}
		if rt, err := logx.New(cfg); err == nil || rt != nil {
			t.Fatalf("accepted invalid config %+v", cfg)
		}
	}
	if _, err := os.Stat(filepath.Dir(path)); !errors.Is(err, os.ErrNotExist) {
		t.Error("created output directory before validation")
	}
	if _, err := logx.New(logx.Config{Outputs: []logx.OutputConfig{{Type: "file"}}}); err == nil {
		t.Fatal("empty path accepted")
	}
	if old != slog.Default() {
		t.Fatal("global logger changed")
	}
	defer func() {
		if recover() == nil {
			t.Fatal("MustNew did not panic")
		}
	}()
	logx.MustNew(logx.Config{Backend: "missing"})
}

func TestSlogContract(t *testing.T) {
	bothBackends(t, func(t *testing.T, backend string) {
		rt, path := newFileRuntime(t, logx.Config{Backend: backend})
		if err := slogtest.TestHandler(rt.Logger().Handler(), func() []map[string]any {
			return readJSONLines(t, path)
		}); err != nil {
			t.Error(err)
		}
	})
}

func TestContextAndDynamicLevel(t *testing.T) {
	bothBackends(t, func(t *testing.T, backend string) {
		rt, path := newFileRuntime(t, logx.Config{Backend: backend, Service: "orders", Environment: "prod"})
		logger := rt.Logger().With("bound", "yes")
		ctx := logx.WithContext(context.Background(), logger)
		ctx = logx.WithContext(ctx, nil)
		ctx = logx.WithAttrs(ctx, slog.String("request_id", "request"))
		derived := logx.WithAttrs(ctx, slog.String("region", "west"))
		if logx.FromContext(derived) != logger {
			t.Fatal("lost context logger")
		}
		logger.DebugContext(ctx, "hidden")
		rt.SetLevel(-8)
		if rt.Level() != -8 || !logger.Enabled(derived, -8) || logger.Enabled(ctx, -9) {
			t.Fatal("unexpected custom level")
		}
		logx.FromContext(derived).Log(derived, -8, "visible", "id", "ord-1")
		rt.SetLevel(slog.LevelWarn)
		logger.Info("hidden too")
		logger.WarnContext(logx.WithAttrs(ctx), "parent")
		records := readJSONLines(t, path)
		if len(records) != 2 {
			t.Fatalf("records = %v", records)
		}
		for k, want := range map[string]string{
			"msg": "visible", "id": "ord-1", "env": "prod", "service": "orders",
			"bound": "yes", "request_id": "request", "region": "west",
		} {
			if got := records[0][k]; got != want {
				t.Errorf("%s = %v, want %s", k, got, want)
			}
		}
		if _, ok := records[1]["region"]; ok {
			t.Error("child attributes leaked to parent")
		}
	})
}

func TestMultipleOutputsWriteSameRecord(t *testing.T) {
	bothBackends(t, func(t *testing.T, backend string) {
		dir := t.TempDir()
		a, b := filepath.Join(dir, "first.log"), filepath.Join(dir, "second.log")
		rt := logx.MustNew(logx.Config{Backend: backend, Outputs: []logx.OutputConfig{
			{Type: "file", Path: a}, {Type: "file", Path: b},
		}})
		rt.Logger().Info("multi output", "route", "orders")
		if err := rt.Close(); err != nil {
			t.Fatal(err)
		}
		left, err := os.ReadFile(a)
		if err != nil {
			t.Fatal(err)
		}
		right, err := os.ReadFile(b)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(left, right) || !bytes.Contains(left, []byte("orders")) {
			t.Fatal("outputs differ or are empty")
		}
	})
}

func TestFailedWriteDoesNotSkipNextOutput(t *testing.T) {
	bothBackends(t, func(t *testing.T, backend string) {
		dir := t.TempDir()
		small, large := filepath.Join(dir, "small.log"), filepath.Join(dir, "large.log")
		rt := logx.MustNew(logx.Config{Backend: backend, Outputs: []logx.OutputConfig{
			{Type: "file", Path: small, MaxSize: 1}, {Type: "file", Path: large, MaxSize: 2},
		}})
		rt.Logger().Info("large", "body", strings.Repeat("x", 1<<20))
		rt.Logger().Info("small")
		stats := rt.OutputStats()
		if len(stats) != 2 {
			t.Fatalf("expected two outputs, got %d", len(stats))
		}
		if s := stats[0]; s.Writes != 1 || s.Failures != 1 || s.LastError == nil || s.LastErrorAt.IsZero() {
			t.Fatalf("small file stats = %+v", s)
		}
		if s := stats[1]; s.Writes != 2 || s.Failures != 0 || s.Path != large || s.Index != 1 {
			t.Fatalf("large file stats = %+v", s)
		}
		last := stats[0].LastError
		stats[0].Failures = 0
		err := rt.Close()
		if err == nil || !errors.Is(err, last) || rt.Close() != err {
			t.Fatalf("Close() = %v", err)
		}
		if rt.OutputStats()[0].Failures != 1 {
			t.Fatal("stats snapshot mutated internal state")
		}
		if records := readJSONLines(t, small); len(records) != 1 || records[0]["msg"] != "small" {
			t.Fatal("unexpected records in small file")
		}
		if records := readJSONLines(t, large); len(records) != 2 || records[0]["msg"] != "large" || records[1]["msg"] != "small" {
			t.Fatal("second output lost records")
		}
	})
}

func TestDailyRotationMovesStaleFileOnFirstWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "daily.log")
	if err := os.WriteFile(path, []byte("old log\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	yesterday := time.Now().AddDate(0, 0, -1)
	if err := os.Chtimes(path, yesterday, yesterday); err != nil {
		t.Fatalf("Chtimes() error = %v", err)
	}

	rt, err := logx.New(logx.Config{
		Outputs: []logx.OutputConfig{{Type: "file", Path: path, RotateDaily: true}},
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	rt.Logger().InfoContext(context.Background(), "today")
	if err := rt.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	records := readJSONLines(t, path)
	if got := records[0]["msg"]; got != "today" {
		t.Fatalf("msg = %v", got)
	}

	backups, err := filepath.Glob(filepath.Join(dir, "daily-*.log"))
	if err != nil {
		t.Fatalf("Glob() error = %v", err)
	}
	if len(backups) != 1 {
		t.Fatalf("backup count = %d, want 1 (%v)", len(backups), backups)
	}
	backup, err := os.ReadFile(backups[0])
	if err != nil {
		t.Fatalf("ReadFile(%q) error = %v", backups[0], err)
	}
	if string(backup) != "old log\n" {
		t.Fatalf("backup content = %q", backup)
	}
}

func TestRepeatedFileRuntimeClose(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	for i := 0; i < 100; i++ {
		rt := logx.MustNew(logx.Config{Outputs: []logx.OutputConfig{{Type: "file", Path: path}}})
		rt.Logger().Info("cycle", "index", i)
		if err := rt.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(readJSONLines(t, path)); n != 100 {
		t.Fatalf("records = %d", n)
	}
}

func TestMaintenanceStatsSurviveRecovery(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "app-2026-12-01T00-00-00.000.log")
	if err := os.WriteFile(archive, []byte("history"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(archive+".gz", 0700); err != nil {
		t.Fatal(err)
	}
	rt := logx.MustNew(logx.Config{Outputs: []logx.OutputConfig{
		{Type: "file", Path: filepath.Join(dir, "other.log")},
		{Type: "file", Path: filepath.Join(dir, "app.log"), Compress: true, MaxSize: 1, MaxBackups: -1, MaxAge: -1},
	}})
	defer rt.Close()
	rt.Logger().Info("first")
	deadline := time.Now().Add(5 * time.Second)
	for rt.OutputStats()[1].MaintenanceFailures == 0 {
		if time.Now().After(deadline) {
			t.Fatal("background error was not reported")
		}
		runtime.Gosched()
	}
	stat := rt.OutputStats()[1]
	if stat.Failures != 0 || stat.Writes != 1 || stat.MaintenanceFailures != 1 || stat.LastMaintenanceErrorAt.IsZero() || !errors.Is(stat.LastMaintenanceError, os.ErrExist) {
		t.Fatalf("unexpected maintenance stats: %+v", stat)
	}
	if err := os.Remove(archive + ".gz"); err != nil {
		t.Fatal(err)
	}
	payload := strings.Repeat("x", 1<<19)
	rt.Logger().Info("second", "data", payload)
	rt.Logger().Info("third", "data", payload)
	if err := rt.Close(); !errors.Is(err, stat.LastMaintenanceError) || rt.Close() != err {
		t.Fatalf("expected persistent maintenance error, got %v", err)
	}
	if info, err := os.Stat(archive + ".gz"); err != nil || !info.Mode().IsRegular() {
		t.Fatal("failed to retry compression")
	}
	stats := rt.OutputStats()
	if stats[0].MaintenanceFailures != 0 || stats[1].Failures != 0 || stats[1].Writes != 3 || stats[1].MaintenanceFailures != 1 || stats[1].LastMaintenanceError != stat.LastMaintenanceError {
		t.Fatalf("unexpected stats after retry: %+v", stats)
	}
}
