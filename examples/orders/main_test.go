package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/dzlzh/logx"
)

func TestOrders(t *testing.T) {
	for _, backend := range []string{"zap", "native"} {
		t.Run(backend+"/requests", func(t *testing.T) { checkRequests(t, backend) })
		t.Run(backend+"/closed_stdout", func(t *testing.T) { checkClosedStdout(t, backend) })
		t.Run(backend+"/concurrent", func(t *testing.T) { checkConcurrentOrders(t, backend) })
	}
}

func checkRequests(t *testing.T, backend string) {
	dir := t.TempDir()
	path := filepath.Join(dir, "orders.log")
	stdout, err := os.CreateTemp(dir, "stdout")
	if err != nil {
		t.Fatal(err)
	}
	original := slog.Default()
	stats, err := runWithStdout(backend, path, stdout)
	if err := errors.Join(err, stdout.Close()); err != nil {
		t.Fatal(err)
	}
	if slog.Default() != original {
		t.Error("example replaced the default logger")
	}
	if len(stats) != 2 || stats[0].Type != "stdout" || stats[1].Path != path {
		t.Fatalf("unexpected outputs: %+v", stats)
	}
	for _, s := range stats {
		if s.Writes != 3 || s.Failures != 0 || s.MaintenanceFailures != 0 {
			t.Errorf("unexpected stats after close: %+v", s)
		}
	}

	data := readFile(t, path)
	if !bytes.Equal(data, readFile(t, stdout.Name())) {
		t.Fatal("file and stdout differ")
	}
	records := decodeRecords(t, data)
	want := []struct{ level, msg, requestID, orderID, reason string }{
		{"info", "order created", "req-1", "ord-1", ""},
		{"debug", "validating order", "req-2", "", ""},
		{"error", "order rejected", "req-2", "", "missing order_id"},
	}
	if len(records) != len(want) {
		t.Fatalf("got %d records, want %d", len(records), len(want))
	}
	for i, w := range want {
		r := records[i]
		if !strings.EqualFold(r["level"], w.level) || r["msg"] != w.msg ||
			r["request_id"] != w.requestID || r["order_id"] != w.orderID || r["error"] != w.reason {
			t.Errorf("unexpected record %d: %v", i, r)
		}
	}
}

func checkClosedStdout(t *testing.T, backend string) {
	dir := t.TempDir()
	stdout, err := os.CreateTemp(dir, "stdout")
	if err != nil {
		t.Fatal(err)
	}
	if err := stdout.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "orders.log")
	stats, err := runWithStdout(backend, path, stdout)
	if !errors.Is(err, os.ErrClosed) || len(stats) != 2 || stats[0].Failures != 3 ||
		stats[1].Writes != 3 || stats[1].Failures != 0 {
		t.Fatalf("stats = %+v, close error = %v", stats, err)
	}
	if got := len(decodeRecords(t, readFile(t, path))); got != 3 {
		t.Fatalf("got %d file records, want 3", got)
	}
}

func checkConcurrentOrders(t *testing.T, backend string) {
	path := filepath.Join(t.TempDir(), "orders.log")
	rt, err := logx.New(logx.Config{
		Backend: backend,
		Service: "orders",
		Outputs: []logx.OutputConfig{{Type: "file", Path: path}},
	})
	if err != nil {
		t.Fatal(err)
	}
	handler := orderHandler(rt.Logger())
	const count = 100
	pending := make(map[string]string, count)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		reqID, orderID := fmt.Sprintf("req-%d", i), fmt.Sprintf("ord-%d", i)
		pending[reqID] = orderID
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if status := submit(handler, reqID, orderID); status != http.StatusCreated {
				t.Errorf("%s returned %d", reqID, status)
			}
		}()
	}
	close(start)
	wg.Wait()
	if err := rt.Close(); err != nil {
		t.Fatal(err)
	}
	if stats := rt.OutputStats(); len(stats) != 1 || stats[0].Writes != count {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	for _, r := range decodeRecords(t, readFile(t, path)) {
		id := r["request_id"]
		if want, ok := pending[id]; !ok || r["order_id"] != want {
			t.Fatalf("unexpected request and order pair: %v", r)
		}
		delete(pending, id)
	}
	if len(pending) != 0 {
		t.Errorf("missing %d orders", len(pending))
	}
}

// Keep the tests serial while redirecting the process stream.
func runWithStdout(backend, path string, stdout *os.File) ([]logx.OutputStats, error) {
	old := os.Stdout
	os.Stdout = stdout
	defer func() { os.Stdout = old }()
	return run(backend, path)
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func decodeRecords(t *testing.T, data []byte) []map[string]string {
	t.Helper()
	if bytes.Contains(data, []byte("demo-token")) || bytes.Contains(data, []byte("demo-password")) {
		t.Fatal("sensitive value in output")
	}
	var records []map[string]string
	for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
		var r map[string]string
		if err := json.Unmarshal(line, &r); err != nil {
			t.Fatal(err)
		}
		if r["service"] != "orders" || r["token"] != "[REDACTED]" || r["password"] != "[REDACTED]" {
			t.Fatalf("unexpected context fields: %v", r)
		}
		records = append(records, r)
	}
	return records
}
