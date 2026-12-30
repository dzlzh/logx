package logx

import (
	"context"
	"log/slog"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

type blockedHandler struct {
	slog.Handler
	started, release chan struct{}
}

func (b blockedHandler) Handle(ctx context.Context, r slog.Record) error {
	close(b.started)
	<-b.release
	return b.Handler.Handle(ctx, r)
}

func TestCloseDrainsAdmittedRecord(t *testing.T) {
	rt := MustNew(Config{Outputs: []OutputConfig{{Type: "file", Path: filepath.Join(t.TempDir(), "drain.log")}}})
	h := *rt.Logger().Handler().(*handler)
	b := blockedHandler{Handler: h.next, started: make(chan struct{}), release: make(chan struct{})}
	h.next = b
	release := sync.OnceFunc(func() { close(b.release) })
	defer release()
	go slog.New(&h).Info("admitted")
	<-b.started
	result := make(chan error, 1)
	go func() { result <- rt.Close() }()
	deadline := time.Now().Add(5 * time.Second)
	for h.Enabled(context.Background(), slog.LevelInfo) {
		if time.Now().After(deadline) {
			t.Fatal("logger still enabled")
		}
		runtime.Gosched()
	}
	select {
	case <-result:
		t.Fatal("Close returned with an active write")
	default:
	}
	release()
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if got := rt.OutputStats()[0].Writes; got != 1 {
		t.Fatalf("writes = %d", got)
	}
}
