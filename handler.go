package logx

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// All loggers derived from a runtime share level, admission and sampling.
type handlerState struct {
	level    slog.LevelVar
	sampler  *sampler
	redactor redactor
	closed   atomic.Bool
	active   sync.RWMutex
}

type handler struct {
	state *handlerState
	next  slog.Handler
	// A sensitive group is never opened in the backend. Emit a single marker
	// at its parent only if the group contains attributes.
	hiddenGroup string
	hiddenAttrs bool
}

func (h *handler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= h.state.level.Level() && !h.state.closed.Load()
}

func (h *handler) Handle(ctx context.Context, record slog.Record) error {
	if !h.Enabled(ctx, record.Level) {
		return nil
	}
	if s := h.state.sampler; s != nil && !s.keep(record.Level, record.Message, time.Now()) {
		return nil
	}

	attrs := attrsFromContext(ctx)
	if h.hiddenGroup == "" && record.NumAttrs() == 0 && len(attrs) == 0 {
		return h.write(ctx, record)
	}
	out := slog.NewRecord(record.Time, record.Level, record.Message, record.PC)
	if h.hiddenGroup != "" {
		hasAttrs := h.hiddenAttrs || slices.ContainsFunc(attrs, nonEmpty)
		if !hasAttrs {
			record.Attrs(func(a slog.Attr) bool {
				hasAttrs = nonEmpty(a)
				return !hasAttrs
			})
		}
		if hasAttrs {
			out.AddAttrs(slog.String(h.hiddenGroup, redactedValue))
		}
		return h.write(ctx, out)
	}
	add := func(a slog.Attr) bool {
		if a = h.state.redactor.attr(a, 0); !a.Equal(slog.Attr{}) {
			out.AddAttrs(a)
		}
		return true
	}
	record.Attrs(add)
	for _, a := range attrs {
		add(a)
	}
	return h.write(ctx, out)
}

// Field resolution may call arbitrary user code, including Runtime.Close.
// Admit a record only after that code returns, while holding the backend gate.
func (h *handler) write(ctx context.Context, record slog.Record) error {
	h.state.active.RLock()
	defer h.state.active.RUnlock()
	if h.state.closed.Load() {
		return nil
	}
	return h.next.Handle(ctx, record)
}

func (h *handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	child := *h
	if h.hiddenGroup != "" {
		child.hiddenAttrs = h.hiddenAttrs || slices.ContainsFunc(attrs, nonEmpty)
	} else if safe := h.state.redactor.attrs(attrs, 0); len(safe) > 0 {
		child.next = h.next.WithAttrs(safe)
	}
	return &child
}

func (h *handler) WithGroup(name string) slog.Handler {
	if name == "" || h.hiddenGroup != "" {
		return h
	}
	child := *h
	if h.state.redactor.sensitive(name) {
		child.hiddenGroup = name
	} else {
		child.next = h.next.WithGroup(name)
	}
	return &child
}
