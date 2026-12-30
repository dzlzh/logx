package backend

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
)

func TestEncodingsAndCustomLevels(t *testing.T) {
	for _, test := range []struct {
		name, encoding string
		valid          bool
	}{
		{"native", "json", true}, {"native", "text", true}, {"native", "console", false},
		{"zap", "JSON", true}, {"zap", "text", true}, {"zap", "console", true}, {"zap", "xml", false},
		{"other", "json", false},
	} {
		t.Run(test.name+"/"+test.encoding, func(t *testing.T) {
			var buf bytes.Buffer
			h, err := New(test.name, test.encoding, &buf)
			if !test.valid {
				if err == nil {
					t.Fatal("invalid configuration accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			slog.New(h).Log(context.Background(), slog.Level(-8), "trace", "id", "sample")
			if got := buf.String(); !strings.Contains(got, "trace") || !strings.Contains(got, "sample") {
				t.Fatalf("missing custom level log: %s", got)
			}
		})
	}
}
