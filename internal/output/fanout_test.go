package output

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func openGroup(g *Group, configs []Config) error {
	destinations, err := Prepare(configs)
	if err != nil {
		return err
	}
	return destinations.Open(g)
}

type failingWriter struct {
	n                           int
	writeErr, syncErr, closeErr error
	synced, closed              bool
}

func (w *failingWriter) Write([]byte) (int, error) { return w.n, w.writeErr }

func (w *failingWriter) Sync() error {
	w.synced = true
	return w.syncErr
}

func (w *failingWriter) Close() error {
	w.closed = true
	return w.closeErr
}

func TestWriteAttemptsAllOutputsAndCloseReportsFailures(t *testing.T) {
	broken := &failingWriter{writeErr: errors.New("full"), syncErr: errors.New("sync failed"), closeErr: errors.New("close failed")}
	short := &failingWriter{n: 2}
	var healthy bytes.Buffer
	g := Group{
		targets: []target{{broken, broken}, {short, short}, {writer: &healthy}},
		stats:   make([]Stats, 3),
	}
	data := []byte("line\n")
	n, err := g.Write(data)
	if n != 0 || !errors.Is(err, broken.writeErr) || !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("Write() = %d, %v", n, err)
	}
	if healthy.String() != string(data) {
		t.Fatalf("last output = %q", healthy.String())
	}
	stats := g.Stats()
	if stats[0].Failures != 1 || stats[0].LastErrorAt.IsZero() || !errors.Is(stats[1].LastError, io.ErrShortWrite) || stats[2].Writes != 1 {
		t.Fatalf("unexpected stats %+v", stats)
	}
	stats[0].Failures = 0
	if g.Stats()[0].Failures != 1 {
		t.Fatal("Stats exposes mutable state")
	}

	err = g.Close()
	for _, expect := range []error{broken.writeErr, io.ErrShortWrite, broken.syncErr, broken.closeErr} {
		if !errors.Is(err, expect) {
			t.Errorf("Close() = %v, missing %v", err, expect)
		}
	}
	if !short.synced || !short.closed || !broken.closed {
		t.Fatal("failed to release all owned outputs")
	}
}

func TestOpenValidationAndCleanup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "new", "app.log")
	for _, cfg := range []Config{{Type: "file"}, {Type: "unknown"}, {Type: "file", Path: dir}} {
		var g Group
		if err := openGroup(&g, []Config{{Type: "file", Path: path}, cfg}); err == nil {
			t.Fatal("expected invalid output error")
		}
		if _, err := os.Stat(filepath.Dir(path)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("validation created a directory: %v", err)
		}
	}
	block := filepath.Join(dir, "block")
	if err := os.WriteFile(block, nil, 0600); err != nil {
		t.Fatal(err)
	}
	var g Group
	err := openGroup(&g, []Config{{Type: "file", Path: path}, {Type: "file", Path: filepath.Join(block, "error.log")}})
	if err == nil {
		t.Fatal("expected file creation error")
	}
}

func TestStandardStreamsAreBorrowed(t *testing.T) {
	var g Group
	if err := openGroup(&g, []Config{{Type: "stdout"}, {Type: "stderr"}}); err != nil {
		t.Fatal(err)
	}
	for i, w := range []*os.File{os.Stdout, os.Stderr} {
		if g.targets[i].writer != w || g.targets[i].closer != nil {
			t.Errorf("incorrect stream %d", i)
		}
	}
	if err := g.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestOpenRollsBackCreatedTargets(t *testing.T) {
	dir := t.TempDir()
	a, b := &failingWriter{closeErr: errors.New("first close")}, &failingWriter{syncErr: errors.New("second sync")}
	fail := errors.New("cannot open third file")
	var configs []Config
	for _, name := range []string{"a.log", "b.log", "c.log"} {
		configs = append(configs, Config{Type: "file", Path: filepath.Join(dir, name)})
	}
	var g Group
	d, err := Prepare(configs)
	if err != nil {
		t.Fatal(err)
	}
	err = d.open(&g, func(opts fileOptions) (target, error) {
		switch filepath.Base(opts.Path) {
		case "a.log":
			return target{writer: a, closer: a}, nil
		case "b.log":
			return target{writer: b, closer: b}, nil
		default:
			return target{}, fail
		}
	})
	if !a.closed || !b.closed || !a.synced || !b.synced || !errors.Is(err, fail) || !errors.Is(err, a.closeErr) || !errors.Is(err, b.syncErr) {
		t.Fatalf("rollback error = %v, first = %+v, second = %+v", err, a, b)
	}
}
