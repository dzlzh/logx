// Command orders exercises logx through two in-memory HTTP requests.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"

	"github.com/dzlzh/logx"
)

func main() {
	backend := flag.String("backend", "zap", "logging backend (zap or native)")
	path := flag.String("log", "orders.log", "log file path")
	flag.Parse()

	stats, err := run(*backend, *path)
	for _, s := range stats {
		fmt.Fprintf(os.Stderr, "%s writes=%d failures=%d maintenance_failures=%d\n",
			s.Type, s.Writes, s.Failures, s.MaintenanceFailures)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(backend, path string) ([]logx.OutputStats, error) {
	rt, err := logx.New(logx.Config{
		Backend: backend,
		Service: "orders",
		Outputs: []logx.OutputConfig{
			{Type: "stdout"},
			{Type: "file", Path: path},
		},
	})
	if err != nil {
		return nil, err
	}

	handler := orderHandler(rt.Logger())
	created := submit(handler, "req-1", "ord-1")
	rt.SetLevel(slog.LevelDebug)
	rejected := submit(handler, "req-2", "")

	// Both handlers have returned. Close waits for file maintenance to finish.
	err = rt.Close()
	if created != http.StatusCreated || rejected != http.StatusBadRequest {
		err = errors.Join(err, fmt.Errorf("unexpected order responses %d and %d", created, rejected))
	}
	return rt.OutputStats(), err
}

func submit(handler http.Handler, requestID, orderID string) int {
	req := httptest.NewRequest(http.MethodPost, "/orders?order_id="+url.QueryEscape(orderID), nil)
	req.Header.Set("X-Request-ID", requestID)
	// Synthetic values demonstrate redaction without collecting credentials.
	ctx := logx.WithAttrs(req.Context(),
		slog.String("token", "demo-token"), slog.String("password", "demo-password"))
	resp := httptest.NewRecorder()
	handler.ServeHTTP(resp, req.WithContext(ctx))
	return resp.Code
}

func orderHandler(logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := logx.WithContext(r.Context(), logger)
		ctx = logx.WithAttrs(ctx, slog.String("request_id", r.Header.Get("X-Request-ID")))
		if err := createOrder(ctx, r.URL.Query().Get("order_id")); err != nil {
			logger.ErrorContext(ctx, "order rejected", "error", err)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusCreated)
	}
}

func createOrder(ctx context.Context, orderID string) error {
	logger := logx.FromContext(ctx)
	logger.DebugContext(ctx, "validating order")
	if orderID == "" {
		return errors.New("missing order_id")
	}
	logger.InfoContext(ctx, "order created", "order_id", orderID)
	return nil
}
