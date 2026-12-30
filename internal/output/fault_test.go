package output

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPartialWriteAndCloseFailures(t *testing.T) {
	full := errors.New("disk full")
	first := &failingWriter{n: 2, writeErr: full, closeErr: errors.New("close first")}
	second := &failingWriter{n: 4, syncErr: errors.New("sync second"), closeErr: errors.New("close second")}
	var healthy bytes.Buffer
	g := Group{
		targets: []target{{first, first}, {second, second}, {writer: &healthy}},
		stats:   make([]Stats, 3),
	}
	if n, err := g.Write([]byte("line")); n != 2 || !errors.Is(err, full) {
		t.Fatalf("partial write = %d, %v", n, err)
	}
	first.n, first.writeErr = 4, nil
	if _, err := g.Write([]byte("next")); err != nil {
		t.Fatal(err)
	}
	stats := g.Stats()
	if stats[0].Failures != 1 || stats[0].Writes != 1 || !errors.Is(stats[0].LastError, full) ||
		stats[1].Writes != 2 || stats[2].Writes != 2 || healthy.String() != "linenext" {
		t.Fatalf("recovery stats = %+v, output = %q", stats, healthy.String())
	}
	err := g.Close()
	for _, want := range []error{full, first.closeErr, second.syncErr, second.closeErr} {
		if !errors.Is(err, want) {
			t.Errorf("Close missing %v: %v", want, err)
		}
	}
	if !first.closed || !second.closed || !first.synced || !second.synced {
		t.Fatal("failed to release all destinations")
	}
}

func faultGroup(t *testing.T, cfg Config, ops fileOps) (*Group, *fileWriter) {
	t.Helper()
	cfg.Type = "file"
	d, err := Prepare([]Config{cfg})
	if err != nil {
		t.Fatal(err)
	}
	g := new(Group)
	if err := d.open(g, func(opts fileOptions) (target, error) {
		opts.ops = &ops
		return openFile(opts)
	}); err != nil {
		t.Fatal(err)
	}
	w := g.targets[0].writer.(*fileWriter)
	t.Cleanup(func() { _ = w.Close() })
	return g, w
}

func TestRotationFaultRecovery(t *testing.T) {
	for _, stage := range []string{"sync", "rename", "open successor"} {
		t.Run(stage, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "app.log")
			put(t, path, "old")
			if err := os.Chmod(path, 0640); err != nil {
				t.Fatal(err)
			}
			before, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			failure := errors.New(stage)
			fail := true
			ops := fileOptions{}.operations()
			switch stage {
			case "sync":
				ops.sync = func(f *os.File) error {
					if fail {
						return failure
					}
					return f.Sync()
				}
			case "rename":
				ops.rename = func(src, dst string) error {
					if fail {
						return failure
					}
					return os.Rename(src, dst)
				}
			case "open successor":
				ops.open = func(name string, flags int, mode os.FileMode) (*os.File, error) {
					if fail && flags&os.O_CREATE != 0 {
						return nil, failure
					}
					return os.OpenFile(name, flags, mode)
				}
			}
			g, w := faultGroup(t, Config{Path: path, MaxAge: -1, MaxBackups: -1}, ops)
			w.limit = 4
			if _, err := g.Write([]byte("!")); err != nil {
				t.Fatal(err)
			}
			if n, err := g.Write([]byte("fail")); n != 0 || !errors.Is(err, failure) {
				t.Fatalf("Write = %d, %v", n, err)
			}
			if stage == "open successor" {
				wantMissing(t, path)
			} else {
				wantFile(t, path, "old!")
			}
			fail = false
			if _, err := g.Write([]byte("next")); err != nil {
				t.Fatal(err)
			}
			if err := g.Close(); !errors.Is(err, failure) {
				t.Fatalf("Close = %v", err)
			}
			s := g.Stats()[0]
			if s.Writes != 2 || s.Failures != 1 || s.MaintenanceFailures != 0 || !errors.Is(s.LastError, failure) {
				t.Fatalf("stats = %+v", s)
			}
			backups := dailyBackups(t, dir, "app-*.log")
			if len(backups) != 1 {
				t.Fatalf("backups = %v", backups)
			}
			wantFile(t, backups[0], "old!")
			wantFile(t, path, "next")
			if info, err := os.Stat(path); err != nil || info.Mode().Perm() != before.Mode().Perm() {
				t.Errorf("successor mode changed: %v, %v", info, err)
			}
		})
	}
}

func TestMaintenanceFaultRecovery(t *testing.T) {
	for _, stage := range []string{"gzip write", "gzip sync", "publish", "remove source", "expire"} {
		t.Run(stage, func(t *testing.T) {
			dir := t.TempDir()
			archive := filepath.Join(dir, "app-2025-01-01T01-00-00.000Z.log")
			put(t, archive, "original")
			cfg := Config{Path: filepath.Join(dir, "app.log"), MaxAge: -1, MaxBackups: -1, Compress: true}
			failure := errors.New(stage)
			ops := fileOptions{}.operations()
			switch stage {
			case "gzip write":
				ops.gzip = func(_ io.Writer, src io.Reader) error {
					return writeGzip(&failingWriter{writeErr: failure}, src)
				}
			case "gzip sync":
				ops.sync = func(f *os.File) error {
					if filepath.Ext(f.Name()) == ".tmp" {
						return failure
					}
					return f.Sync()
				}
			case "publish":
				ops.rename = func(string, string) error { return failure }
			case "remove source", "expire":
				ops.remove = func(path string) error {
					if filepath.Base(path) == filepath.Base(archive) {
						return failure
					}
					return os.Remove(path)
				}
			}
			other := filepath.Join(dir, "app-2024-01-01T01-00-00.000Z.log.gz")
			newest := filepath.Join(dir, "app-2026-01-01T01-00-00.000Z.log")
			if stage == "expire" {
				cfg.MaxBackups, cfg.Compress = 1, false
				put(t, other, "expired")
				put(t, newest, "protected")
			}
			g, w := faultGroup(t, cfg, ops)
			if _, err := g.Write([]byte("active")); err != nil {
				t.Fatal(err)
			}
			if err := g.Close(); !errors.Is(err, failure) {
				t.Fatalf("Close = %v", err)
			}
			s := g.Stats()[0]
			if s.Writes != 1 || s.Failures != 0 || s.MaintenanceFailures != 1 ||
				!errors.Is(s.LastMaintenanceError, failure) || s.LastMaintenanceErrorAt.IsZero() {
				t.Fatalf("stats = %+v", s)
			}
			wantFile(t, cfg.Path, "active")
			wantFile(t, archive, "original")
			if files := dailyBackups(t, dir, ".logx-*.tmp"); len(files) != 0 {
				t.Fatalf("leftover temporary files: %v", files)
			}
			if stage == "remove source" {
				wantGzip(t, archive+".gz", "original")
			} else {
				wantMissing(t, archive+".gz")
			}
			if stage == "expire" {
				wantMissing(t, other)
				wantFile(t, newest, "protected")
			}
			retry := fileOptions{Config: w.Config}
			if err := retry.maintain(time.Now()); err != nil {
				t.Fatal(err)
			}
			if stage == "remove source" {
				wantFile(t, archive, "original") // Never overwrite an existing pair.
			} else {
				wantMissing(t, archive)
			}
			if stage != "expire" {
				wantGzip(t, archive+".gz", "original")
			}
		})
	}
}
