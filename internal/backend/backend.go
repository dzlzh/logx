// Package backend adapts the configured encoder to slog.
package backend

import (
	"fmt"
	"io"
	"log/slog"
	"strings"
)

// New constructs an encoder. The caller handles level filtering and owns w.
func New(name, encoding string, w io.Writer) (slog.Handler, error) {
	encoding = strings.ToLower(encoding)
	switch name {
	case "zap":
		return newZap(encoding, w)
	case "native":
		return newNative(encoding, w)
	default:
		return nil, fmt.Errorf("unknown log backend %q", name)
	}
}
