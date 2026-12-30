package logx

import (
	"log/slog"
	"reflect"
	"slices"
	"strings"
)

const (
	redactedValue     = "[REDACTED]"
	maxRedactionDepth = 32
)

type redactor map[string]struct{}

func newRedactor(extra []string) redactor {
	r := redactor{"password": {}, "token": {}, "authorization": {}, "secret": {}}
	for _, key := range extra {
		if key != "" {
			r[strings.ToLower(key)] = struct{}{}
		}
	}
	return r
}

func (r redactor) sensitive(key string) bool {
	_, ok := r[strings.ToLower(key)]
	return ok
}

// Check for empty groups without evaluating sensitive LogValuers.
func nonEmpty(a slog.Attr) bool {
	return nonEmptyAt(a, 0)
}

func nonEmptyAt(a slog.Attr, depth int) bool {
	if a.Value.Kind() == slog.KindGroup {
		return depth >= maxRedactionDepth || slices.ContainsFunc(a.Value.Group(), func(child slog.Attr) bool {
			return nonEmptyAt(child, depth+1)
		})
	}
	return !a.Equal(slog.Attr{})
}

func (r redactor) attrs(attrs []slog.Attr, depth int) []slog.Attr {
	safe := make([]slog.Attr, 0, len(attrs))
	for _, a := range attrs {
		if a = r.attr(a, depth); !a.Equal(slog.Attr{}) {
			safe = append(safe, a)
		}
	}
	return safe
}

func (r redactor) attr(a slog.Attr, depth int) slog.Attr {
	if r.sensitive(a.Key) {
		if !nonEmptyAt(a, depth) {
			return slog.Attr{}
		}
		return slog.String(a.Key, redactedValue)
	}
	a.Value = a.Value.Resolve()
	switch a.Value.Kind() {
	case slog.KindGroup:
		if depth >= maxRedactionDepth {
			return slog.String(a.Key, redactedValue)
		}
		children := r.attrs(a.Value.Group(), depth+1)
		if len(children) == 0 {
			return slog.Attr{}
		}
		a.Value = slog.GroupValue(children...)
	case slog.KindAny:
		a.Value = safeAny(a.Value.Any())
	}
	return a
}

// Only pass simple values to the encoder. In particular a custom marshaler
// must never get the opportunity to serialize an opaque object.
func safeAny(v any) slog.Value {
	if v == nil {
		return slog.AnyValue(nil)
	}
	if err, ok := v.(error); ok {
		return slog.StringValue(errorText(err))
	}
	// Named scalar types arrive as KindAny. Convert them to plain values.
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.String:
		return slog.StringValue(rv.String())
	case reflect.Bool:
		return slog.BoolValue(rv.Bool())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return slog.Int64Value(rv.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return slog.Uint64Value(rv.Uint())
	case reflect.Float32, reflect.Float64:
		return slog.Float64Value(rv.Float())
	}
	return slog.StringValue(redactedValue)
}

func errorText(err error) (text string) {
	defer func() {
		// A typed nil error may panic in Error.
		if recover() != nil {
			text = redactedValue
		}
	}()
	return err.Error()
}
