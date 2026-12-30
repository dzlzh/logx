package logx

import (
	"log/slog"
	"strings"
	"testing"
	"time"
)

type sensitiveValue struct{ evaluated *bool }

func (v sensitiveValue) LogValue() slog.Value {
	*v.evaluated = true
	return slog.StringValue("private")
}

func FuzzRedaction(f *testing.F) {
	f.Add("api_key", []byte{0, 1, 2, 3})
	f.Add("Token", []byte{})
	f.Add("密码", []byte(strings.Repeat("a", 40)))
	f.Fuzz(func(t *testing.T, suffix string, levels []byte) {
		if len(suffix) > 128 || len(levels) > 64 {
			return
		}
		extra := "extra_" + suffix
		r := newRedactor([]string{extra})
		keys := []string{"PaSsWoRd", "TOKEN", "authorization", "Secret", extra}
		var evaluated bool
		field := slog.Any(extra, sensitiveValue{&evaluated})
		for _, code := range levels {
			key := keys[int(code)%len(keys)]
			field = slog.Group("scope", field, slog.String(key, "private"),
				slog.Any(key, sensitiveValue{&evaluated}), slog.Int("id", int(code)))
		}
		got := r.attr(field, 0)
		if evaluated {
			t.Fatal("sensitive value was evaluated")
		}
		for depth := 0; depth < min(len(levels), maxRedactionDepth); depth++ {
			if got.Value.Kind() != slog.KindGroup {
				t.Fatalf("missing group at depth %d", depth)
			}
			group := got.Value.Group()
			if len(group) != 4 || group[1].Value.String() != redactedValue || group[2].Value.String() != redactedValue ||
				!group[3].Equal(slog.Int("id", int(levels[len(levels)-1-depth]))) {
				t.Fatalf("incorrect redaction at depth %d", depth)
			}
			got = group[0]
		}
		if got.Value.Kind() != slog.KindString || got.Value.String() != redactedValue {
			t.Fatal("sensitive value or over-depth subtree was exposed")
		}
	})
}

func FuzzSampling(f *testing.F) {
	f.Add(uint8(1), uint8(3), uint8(2), []byte{0, 0, 0, 0, 0, 1, 2, 3, 4, 128, 0})
	f.Add(uint8(0), uint8(0), uint8(0), []byte{1, 1, 2, 2, 64, 1, 255, 1})
	f.Fuzz(func(t *testing.T, first, interval, capacity uint8, events []byte) {
		if len(events) > 512 {
			return
		}
		cfg := SamplingConfig{Window: 8 * time.Second, First: 1 + int(first%8), Thereafter: int(interval % 8), MaxKeys: 1 + int(capacity%16)}
		s, err := newSampler(&cfg)
		if err != nil {
			t.Fatal(err)
		}
		// The low six bits encode level and message, the high two advance
		// a deterministic clock. Model the window without hashing messages.
		counts := make(map[byte]int)
		var now, start int64
		for i, event := range events {
			now += int64(event >> 6)
			if i == 0 || now-start >= 8 {
				clear(counts)
				start = now
			}
			key := event & 63
			want := true
			if counts[key] != 0 || len(counts) < cfg.MaxKeys {
				counts[key]++
				n := counts[key] - cfg.First
				want = n <= 0 || (cfg.Thereafter != 0 && n%cfg.Thereafter == 0)
			}
			got := s.keep(slog.Level(key>>5), string([]byte{key & 31}), time.Unix(now, 0))
			if got != want || len(s.counts) != len(counts) || len(s.counts) > cfg.MaxKeys {
				t.Fatalf("event %d: keep=%t want %t, tracked=%d want %d", i, got, want, len(s.counts), len(counts))
			}
		}
	})
}
