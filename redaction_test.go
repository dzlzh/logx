package logx_test

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/dzlzh/logx"
)

type user struct{ Name, Password string }

func (u user) LogValue() slog.Value {
	return slog.GroupValue(slog.String("name", u.Name), slog.String("PASSWORD", u.Password))
}

type privateData struct{ Token string }

func (p privateData) MarshalJSON() ([]byte, error) { return []byte("\"" + p.Token + "\""), nil }

func TestSensitiveFieldsAndOpaqueObjects(t *testing.T) {
	bothBackends(t, func(t *testing.T, backend string) {
		const hidden = "[REDACTED]"
		const secret = "never-emit-this"
		extra := []string{"Api_Key"}
		rt, path := newFileRuntime(t, logx.Config{Backend: backend, RedactKeys: extra})
		extra[0] = "other"
		logger := rt.Logger().With("authorization", secret, "bound", privateData{secret})
		ctx := logx.WithAttrs(context.Background(), slog.String("ToKeN", secret))
		logger.InfoContext(ctx, "auth",
			"password", secret, "api_KEY", secret,
			slog.Group("nested", "SECRET", secret, "id", "ok"),
			slog.Any("user", user{"alice", secret}),
			slog.Any("map", map[string]string{"token": secret}),
			slog.Any("struct", struct{ Password string }{secret}),
			slog.Any("array", [1]string{secret}),
			slog.Any("bytes", []byte(secret)),
			slog.Any("pointer", &privateData{secret}),
			slog.Any("err", errors.New("denied")),
		)
		logger.WithGroup("request").WithGroup("Secret").With("id", secret).WithGroup("child").InfoContext(ctx, "group", "more", secret)
		logger.WithGroup("secret").With(slog.Attr{}).Info("empty", slog.Attr{})
		logger.WithGroup("secret").With("value", secret).Info("static")
		logger.WithGroup("secret").Info("dynamic", "token", secret)
		logger.With(slog.Group("secret")).Info("parent", "field", "ok")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), secret) {
			t.Fatalf("leaked data: %s", data)
		}
		rows := readJSONLines(t, path)
		if len(rows) != 6 {
			t.Fatalf("got %d records", len(rows))
		}
		for _, k := range []string{"authorization", "ToKeN", "password", "api_KEY", "bound", "map", "struct", "array", "bytes", "pointer"} {
			if rows[0][k] != hidden {
				t.Errorf("%s = %v", k, rows[0][k])
			}
		}
		nested := rows[0]["nested"].(map[string]any)
		u := rows[0]["user"].(map[string]any)
		if rows[0]["err"] != "denied" || nested["id"] != "ok" || nested["SECRET"] != hidden || u["name"] != "alice" || u["PASSWORD"] != hidden {
			t.Fatalf("incorrect fields: %+v", rows[0])
		}
		if rows[1]["request"].(map[string]any)["Secret"] != hidden || rows[2]["secret"] != nil ||
			rows[3]["secret"] != hidden || rows[4]["secret"] != hidden || rows[5]["field"] != "ok" || rows[5]["secret"] != nil {
			t.Fatalf("unexpected group handling: %+v", rows[1:])
		}
	})
}

type brokenError struct{}

func (*brokenError) Error() string { panic("unavailable") }

func TestScalarValuesAndErrors(t *testing.T) {
	type name string
	type active bool
	type id int
	type size uint
	type price float64
	bothBackends(t, func(t *testing.T, backend string) {
		rt, path := newFileRuntime(t, logx.Config{Backend: backend})
		var err *brokenError
		rt.Logger().Info("test", "a", name("ok"), "b", active(true), "c", id(42), "d", size(5), "e", price(3.14), "f", nil, "err", err)
		row := readJSONLines(t, path)[0]
		for k, want := range map[string]any{"a": "ok", "b": true, "c": 42.0, "d": 5.0, "e": 3.14, "f": nil, "err": "[REDACTED]"} {
			if got, ok := row[k]; !ok || got != want {
				t.Errorf("%s = %v, want %v", k, got, want)
			}
		}
	})
}

type nestedValue struct{}

func (nestedValue) LogValue() slog.Value {
	return slog.GroupValue(slog.Any("nested", nestedValue{}))
}

func TestRedactionDepth(t *testing.T) {
	bothBackends(t, func(t *testing.T, backend string) {
		rt, path := newFileRuntime(t, logx.Config{Backend: backend})
		group := slog.String("leaf", "too deep")
		for i := 0; i < 64; i++ {
			group = slog.Group("nested", group)
		}
		rt.Logger().Info("deep", group, "id", "kept")
		rt.Logger().With("nested", nestedValue{}).Info("cycle", "id", "kept")
		rt.Logger().WithGroup("secret").Info("hidden", group)
		rows := readJSONLines(t, path)
		if len(rows) != 3 || rows[2]["secret"] != "[REDACTED]" {
			t.Fatalf("unexpected groups: %v", rows)
		}
		for _, row := range rows[:2] {
			if row["id"] != "kept" {
				t.Fatal("lost sibling")
			}
			v := row
			for i := 0; i < 32; i++ {
				next, ok := v["nested"].(map[string]any)
				if !ok {
					t.Fatalf("expected group at depth %d", i+1)
				}
				v = next
			}
			if v["nested"] != "[REDACTED]" {
				t.Errorf("unexpected value past limit: %v", v)
			}
		}
	})
}
