package logx_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dzlzh/logx"
)

const (
	soakWorkers = 8
	soakRecords = 256
	soakBatch   = soakWorkers * soakRecords
)

type soakTotals struct {
	writes, failures atomic.Uint64
}

// TestRuntimeSoak is opt-in. Each five-second batch has a bounded amount of
// data and uses fresh runtimes so that leaks accumulate across many closes.
func TestRuntimeSoak(t *testing.T) {
	input := os.Getenv("LOGX_SOAK_DURATION")
	if input == "" {
		t.Skip("set LOGX_SOAK_DURATION to run the soak test")
	}
	duration, err := time.ParseDuration(input)
	if err != nil || duration <= 0 {
		t.Fatalf("invalid LOGX_SOAK_DURATION %q", input)
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	nextReport := start.Add(10 * time.Second)
	end := start.Add(duration)
	var totals soakTotals
	for batch := 1; ; batch++ {
		until := start.Add(time.Duration(batch) * 5 * time.Second)
		if until.After(end) {
			until = end
		}
		results := make(chan error, 2)
		for _, backend := range []string{"zap", "native"} {
			go func(name string) {
				results <- runSoakBatch(name, filepath.Join(root, name), until, &totals)
			}(backend)
		}
		if err := errors.Join(<-results, <-results); err != nil {
			t.Fatalf("batch %d: %v", batch, err)
		}
		fdCount, err := checkSoakFiles(root)
		if err != nil {
			t.Fatal(err)
		}
		for _, backend := range []string{"zap", "native"} {
			if err := os.RemoveAll(filepath.Join(root, backend)); err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(time.Until(until))
		finished := !time.Now().Before(end)
		if finished || !time.Now().Before(nextReport) {
			runtime.GC()
			var mem runtime.MemStats
			runtime.ReadMemStats(&mem)
			var stacks bytes.Buffer
			if err := pprof.Lookup("goroutine").WriteTo(&stacks, 2); err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(stacks.Bytes(), []byte("output.fileOptions.runMaintenance(")) {
				t.Fatalf("maintenance worker survived Close\n%s", &stacks)
			}
			t.Logf("elapsed=%s batches=%d records=%d writes=%d failures=%d heap=%d goroutines=%d fds=%d",
				time.Since(start).Round(time.Second), batch, batch*2*soakBatch, totals.writes.Load(), totals.failures.Load(),
				mem.HeapAlloc, runtime.NumGoroutine(), fdCount)
			nextReport = nextReport.Add(10 * time.Second)
		}
		if finished {
			break
		}
	}
}

func runSoakBatch(backend, dir string, until time.Time, totals *soakTotals) error {
	rt, err := logx.New(logx.Config{
		Backend:  backend,
		Sampling: &logx.SamplingConfig{First: 1, Window: time.Hour, MaxKeys: 128},
		Outputs: []logx.OutputConfig{
			{Type: "file", Path: filepath.Join(dir, "all.log"), MaxSize: 1, MaxBackups: 4, Compress: true},
			{Type: "file", Path: filepath.Join(dir, "tail.log"), MaxSize: 1, MaxBackups: 1},
		},
	})
	if err != nil {
		return err
	}
	logger := rt.Logger()
	ctx := logx.WithAttrs(context.Background(), slog.String("backend", backend), slog.String("token", "private"))
	body := strings.Repeat("x", 1536)
	// Keep one occurrence and drop duplicates even after saturating MaxKeys.
	logger.InfoContext(ctx, "repeat", "id", 0, "body", body)
	var wg sync.WaitGroup
	start := time.Now()
	span := until.Sub(start)
	for worker := 0; worker < soakWorkers; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < soakRecords; i++ {
				if i%16 == 0 {
					time.Sleep(time.Until(start.Add(span * time.Duration(i) / soakRecords)))
					rt.SetLevel(slog.LevelInfo - slog.Level((worker+i/16)%2)*4)
					_ = rt.OutputStats()
					logger.InfoContext(ctx, "repeat", "id", -1)
				}
				id := worker*soakRecords + i
				if id != 0 {
					logger.InfoContext(ctx, "item-"+strconv.Itoa(id), "id", id, "body", body)
				}
			}
		}(worker)
	}
	wg.Wait()
	closed := make(chan error, 1)
	go func() { closed <- rt.Close() }()
	closeErr := errors.Join(rt.Close(), <-closed)
	for _, s := range rt.OutputStats() {
		totals.writes.Add(s.Writes)
		totals.failures.Add(s.Failures + s.MaintenanceFailures)
		if s.Writes != soakBatch || s.Failures != 0 || s.MaintenanceFailures != 0 {
			return fmt.Errorf("%s unexpected stats: %+v", backend, s)
		}
	}
	if closeErr != nil {
		return fmt.Errorf("%s Close: %w", backend, closeErr)
	}
	return verifySoakFiles(dir, backend)
}

func verifySoakFiles(dir, backend string) error {
	var streams [2][]int
	for i, base := range []string{"all", "tail"} {
		paths, err := filepath.Glob(filepath.Join(dir, base+"-*.log*"))
		if err != nil {
			return err
		}
		// This payload fills three archives and part of the active file.
		if (i == 0 && len(paths) != 3) || (i == 1 && len(paths) != 1) {
			return fmt.Errorf("%s unexpected archives: %v", base, paths)
		}
		for _, path := range paths {
			if strings.HasSuffix(path, ".gz") != (i == 0) {
				return fmt.Errorf("unexpected compression: %s", path)
			}
		}
		for _, path := range append(paths, filepath.Join(dir, base+".log")) {
			if err := readSoakFile(path, backend, &streams[i]); err != nil {
				return fmt.Errorf("%s: %w", path, err)
			}
		}
	}
	all, tail := streams[0], streams[1]
	if len(all) != soakBatch || len(tail) == 0 || len(tail) > len(all) || !slices.Equal(tail, all[len(all)-len(tail):]) {
		return fmt.Errorf("%s inconsistent outputs: %d and %d records", backend, len(all), len(tail))
	}
	seen := make([]bool, soakBatch)
	for _, id := range all {
		if id < 0 || id >= len(seen) || seen[id] {
			return fmt.Errorf("%s unexpected or duplicate id %d", backend, id)
		}
		seen[id] = true
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 6 {
		return fmt.Errorf("unexpected batch contents: %v, %v", entries, err)
	}
	return nil
}

func readSoakFile(path, backend string, ids *[]int) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	var r io.Reader = f
	if strings.HasSuffix(path, ".gz") {
		gz, err := gzip.NewReader(f)
		if err != nil {
			return err
		}
		defer gz.Close()
		r = gz
	}
	dec := json.NewDecoder(r)
	for {
		var row struct {
			ID                   *int
			Backend, Token, Body string
		}
		if err := dec.Decode(&row); err == io.EOF {
			return nil // Includes gzip checksum validation.
		} else if err != nil {
			return err
		}
		if row.ID == nil || row.Backend != backend || row.Token != "[REDACTED]" || len(row.Body) != 1536 {
			return errors.New("incomplete or unredacted record")
		}
		*ids = append(*ids, *row.ID)
	}
}

func checkSoakFiles(root string) (int, error) {
	if runtime.GOOS != "linux" {
		return -1, nil
	}
	const dir = "/proc/self/fd"
	fds, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	for _, fd := range fds {
		name, err := os.Readlink(filepath.Join(dir, fd.Name()))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return 0, err
		}
		if strings.HasPrefix(name, root+"/") {
			return 0, fmt.Errorf("still open after Close: %s", name)
		}
	}
	return len(fds), nil
}
