package logx

import (
	"log/slog"
	"testing"
	"time"
)

func TestSamplerWindowAndCapacity(t *testing.T) {
	cfg := SamplingConfig{Window: time.Second, First: 1, Thereafter: 2, MaxKeys: 2}
	s, err := newSampler(&cfg)
	if err != nil {
		t.Fatal(err)
	}
	cfg.First = 99 // A caller's later config changes must not affect the runtime.
	start := time.Unix(10, 0)
	for i, want := range []bool{true, false, true, false, true} {
		if got := s.keep(slog.LevelInfo, "msg", start); got != want {
			t.Errorf("occurrence %d = %v, want %v", i+1, got, want)
		}
	}
	if !s.keep(slog.LevelWarn, "msg", start) || s.keep(slog.LevelWarn, "msg", start) {
		t.Fatal("levels must have separate counts")
	}
	for i := 0; i < 10; i++ {
		if !s.keep(slog.LevelInfo, "overflow", start) {
			t.Fatal("untracked key was sampled")
		}
	}
	if len(s.counts) != 2 || s.keep(slog.LevelInfo, "msg", start.Add(time.Second-time.Nanosecond)) {
		t.Fatal("full window lost a tracked counter")
	}
	if !s.keep(slog.LevelInfo, "msg", start.Add(time.Second)) || len(s.counts) != 1 {
		t.Fatal("counters did not reset at the window boundary")
	}
}

func TestSamplerDefaults(t *testing.T) {
	if s, err := newSampler(nil); s != nil || err != nil {
		t.Fatal("nil sampling should allocate no state")
	}
	s, err := newSampler(&SamplingConfig{})
	if err != nil {
		t.Fatal(err)
	}
	if s.cfg.Window != time.Second || s.cfg.MaxKeys != 4096 {
		t.Fatalf("unexpected defaults %+v", s.cfg)
	}
	now := time.Now()
	for i := 1; i <= 201; i++ {
		if s.keep(slog.LevelDebug, "repeat", now) != (i <= 100) {
			t.Fatalf("wrong decision at %d", i)
		}
	}
}
