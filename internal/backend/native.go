package backend

import (
	"fmt"
	"io"
	"log/slog"
	"math"
)

func newNative(encoding string, w io.Writer) (slog.Handler, error) {
	opts := &slog.HandlerOptions{Level: slog.Level(math.MinInt)}
	switch encoding {
	case "json":
		return slog.NewJSONHandler(w, opts), nil
	case "text":
		return slog.NewTextHandler(w, opts), nil
	default:
		return nil, fmt.Errorf("unknown log encoding %q", encoding)
	}
}
