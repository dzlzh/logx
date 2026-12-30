package logx_test

import (
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/dzlzh/logx"
)

type logValueFunc func() slog.Value

func (f logValueFunc) LogValue() slog.Value { return f() }

func TestSamplingPrecedesResolutionAndSharesCounts(t *testing.T) {
	bothBackends(t, func(t *testing.T, backend string) {
		rt, path := newFileRuntime(t, logx.Config{Backend: backend, Sampling: &logx.SamplingConfig{Window: time.Hour, First: 1}})
		child := rt.Logger().WithGroup("request").With("id", 1)
		calls := 0
		value := logValueFunc(func() slog.Value { calls++; return slog.StringValue("ok") })
		ctx := logx.WithAttrs(context.Background(), slog.Any("from_context", value))
		rt.Logger().Info("repeat", "password", value)
		for i := 0; i < 200; i++ {
			child.InfoContext(ctx, "repeat", "value", value)
		}
		if calls != 0 || len(readJSONLines(t, path)) != 1 {
			t.Fatalf("resolved %d discarded attributes", calls)
		}
		child.WarnContext(ctx, "repeat", "value", value)
		if calls != 2 || rt.OutputStats()[0].Writes != 2 {
			t.Fatal("new level did not pass through")
		}
	})
}

type callbackError func() string

func (e callbackError) Error() string { return e() }

func TestCallbackCanCloseRuntime(t *testing.T) {
	bothBackends(t, func(t *testing.T, backend string) {
		for _, kind := range []string{"LogValue", "Error"} {
			t.Run(kind, func(t *testing.T) {
				rt := logx.MustNew(logx.Config{Backend: backend})
				logger := rt.Logger().With("id", 1)
				closed := make(chan error, 1)
				closeRuntime := func() string { closed <- rt.Close(); return "done" }
				var attr any = callbackError(closeRuntime)
				if kind == "LogValue" {
					attr = logValueFunc(func() slog.Value { return slog.StringValue(closeRuntime()) })
				}
				done := make(chan struct{})
				go func() { defer close(done); logger.Info("discard", "field", attr) }()
				select {
				case <-done:
				case <-time.After(2 * time.Second):
					t.Fatal("Close blocked in callback")
				}
				select {
				case err := <-closed:
					if err != nil {
						t.Fatal(err)
					}
				default:
					t.Fatal("callback was skipped")
				}
				if logger.Enabled(context.Background(), slog.LevelError) || rt.OutputStats()[0].Writes != 0 {
					t.Fatal("record admitted after callback closed runtime")
				}
			})
		}
	})
}

func TestConcurrentCloseDuringResolution(t *testing.T) {
	bothBackends(t, func(t *testing.T, backend string) {
		rt, path := newFileRuntime(t, logx.Config{Backend: backend})
		logger := rt.Logger().With("id", 1)
		logger.Info("before")
		entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
		unblock := sync.OnceFunc(func() { close(release) })
		defer unblock()
		go func() {
			defer close(done)
			logger.Info("resolving", "slow", logValueFunc(func() slog.Value {
				close(entered)
				<-release
				return slog.StringValue("done")
			}))
		}()
		<-entered
		const closers = 8
		closed := make(chan error, closers)
		for i := 0; i < closers; i++ {
			go func() { closed <- rt.Close() }()
		}
		for i := 0; i < closers; i++ {
			select {
			case err := <-closed:
				if err != nil {
					t.Error(err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("close waited on field resolution")
			}
		}
		unblock()
		<-done
		logger.Error("after")
		if err := logger.Handler().Handle(context.Background(), slog.NewRecord(time.Now(), slog.LevelError, "direct", 0)); err != nil {
			t.Error(err)
		}
		if rows := readJSONLines(t, path); len(rows) != 1 || rows[0]["msg"] != "before" || rt.OutputStats()[0].Writes != 1 {
			t.Fatalf("unexpected writes: %v", rows)
		}
	})
}

func TestConcurrentLoggingAndLevelChanges(t *testing.T) {
	bothBackends(t, func(t *testing.T, backend string) {
		rt, path := newFileRuntime(t, logx.Config{Backend: backend, Sampling: &logx.SamplingConfig{Window: time.Hour, First: 10, Thereafter: 3}})
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func(worker int) {
				defer wg.Done()
				logger := rt.Logger().With("worker", worker).WithGroup("work")
				for j := 0; j < 50; j++ {
					rt.SetLevel(slog.Level(-worker))
					logger.Info("work", "task", j)
					_ = rt.OutputStats()
				}
			}(i)
		}
		wg.Wait()
		const want = 10 + (8*50-10)/3
		if n := len(readJSONLines(t, path)); n != want || rt.OutputStats()[0].Writes != want {
			t.Fatalf("got %d records, want %d", n, want)
		}
	})
}
