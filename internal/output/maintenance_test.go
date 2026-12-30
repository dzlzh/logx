package output

import (
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func put(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func wantFile(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != want {
		t.Fatalf("%s: got %q, %v, want %q", path, data, err, want)
	}
}

func wantMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected no file %s, stat error %v", path, err)
	}
}

func wantGzip(t *testing.T, path, want string) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(gz)
	if err != nil || string(data) != want {
		t.Fatalf("%s: got %q, %v, want %q", path, data, err, want)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestLegacyRetentionAndCompression(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.Local)
	name := func(days int) string {
		return filepath.Join(dir, "app-"+now.AddDate(0, 0, -days).Format(legacyBackupLayout)+".log")
	}
	opts := fileOptions{Config: Config{Path: filepath.Join(dir, "app.log"), MaxAge: 7, MaxBackups: 3, Compress: true},
		active: activePaths{pathKey(name(10)): true}}
	// A compressed and an uncompressed copy count as one backup.
	put(t, name(1), "original")
	put(t, name(1)+".gz", "existing")
	put(t, name(2), "two")
	put(t, name(3)+".gz", "three")
	put(t, name(4), "four")
	put(t, name(4)+".gz", "four zipped")
	put(t, name(10), "active")
	other := []string{"app.log", "app-2020-01-01T01-01-01.000.log.bak", "app-2020-29-59T01-01-01.000.log", "other-2020-01-01T01-01-01.000.log", "app-short.log"}
	for _, f := range other {
		put(t, filepath.Join(dir, f), "untouched")
	}
	if err := opts.maintain(now); err != nil {
		t.Fatal(err)
	}
	wantFile(t, name(1), "original")
	wantFile(t, name(1)+".gz", "existing")
	wantMissing(t, name(2))
	wantGzip(t, name(2)+".gz", "two")
	wantFile(t, name(3)+".gz", "three")
	wantMissing(t, name(4))
	wantMissing(t, name(4)+".gz")
	wantFile(t, name(10), "active")
	for _, f := range other {
		wantFile(t, filepath.Join(dir, f), "untouched")
	}

	opts.MaxBackups = 0
	put(t, name(6), "six")
	put(t, name(9), "nine")
	if err := opts.maintain(now); err != nil {
		t.Fatal(err)
	}
	wantGzip(t, name(6)+".gz", "six")
	wantMissing(t, name(9))
	wantMissing(t, name(9)+".gz")
}

func TestMaintenanceSkipsSymlinkAndDirectory(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "other.log")
	put(t, path, "safe")
	link := filepath.Join(dir, "app-2000-01-01T00-00-00.000.log")
	requireLink(t, os.Symlink(path, link))
	if err := os.Mkdir(link+".gz", 0700); err != nil {
		t.Fatal(err)
	}
	opts := fileOptions{Config: Config{Path: filepath.Join(dir, "app.log"), MaxAge: 1, Compress: true}}
	if err := opts.maintain(time.Now()); err != nil {
		t.Fatal(err)
	}
	wantFile(t, link, "safe")
	if info, err := os.Stat(link + ".gz"); err != nil || !info.IsDir() {
		t.Fatal("backup-like directory removed")
	}
}

func TestMaintenanceWorkerAndDrain(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		var g Group
		path := filepath.Join(t.TempDir(), "app.log")
		if err := openGroup(&g, []Config{{Type: "file", Path: path, Compress: enabled, MaxBackups: -1, MaxAge: -1}}); err != nil {
			t.Fatal(err)
		}
		w := g.targets[0].writer.(*fileWriter)
		if w.done != nil {
			t.Fatal("worker started before first write")
		}
		w.limit = 4
		for _, data := range []string{"one", "two", "last"} {
			if _, err := g.Write([]byte(data)); err != nil {
				t.Fatal(err)
			}
		}
		if err := g.Close(); err != nil {
			t.Fatal(err)
		}
		if (w.done != nil) != enabled {
			t.Fatalf("unexpected worker, compression = %t", enabled)
		}
		if enabled {
			select {
			case <-w.done:
			default:
				t.Fatal("worker still running")
			}
			files := dailyBackups(t, filepath.Dir(path), "app-*.log.gz")
			if len(files) != 2 {
				t.Fatalf("backups after Close = %v", files)
			}
			wantGzip(t, files[0], "one")
			wantGzip(t, files[1], "two")
		}
		wantFile(t, path, "last")
		if _, err := w.Write(nil); !errors.Is(err, os.ErrClosed) {
			t.Errorf("write after close: %v", err)
		}
	}
}

func TestPendingMaintenanceUsesLatestCutoff(t *testing.T) {
	w := newFileWriter(fileOptions{})
	// Hold off consumption to simulate a worker busy with the previous scan.
	w.pending = make(chan time.Time, 1)
	now := time.Now()
	w.schedule(now.AddDate(0, 0, -1))
	w.schedule(now)
	if got := <-w.pending; !got.Equal(now) {
		t.Fatalf("queued maintenance time = %v, want %v", got, now)
	}
}

func TestMaintenanceFailureAndRetry(t *testing.T) {
	dir := t.TempDir()
	opts := fileOptions{Config: Config{Path: filepath.Join(dir, "app.log"), Compress: true}}
	backup := filepath.Join(dir, "app-2026-12-01T00-00-00.000.log")
	put(t, backup, "important")
	// A directory in the destination slot prevents publishing the gzip.
	if err := os.Mkdir(backup+".gz", 0700); err != nil {
		t.Fatal(err)
	}
	if err := opts.maintain(time.Now()); !errors.Is(err, os.ErrExist) {
		t.Fatalf("compression failure = %v", err)
	}
	wantFile(t, backup, "important")
	if files := dailyBackups(t, dir, ".logx-*.tmp"); len(files) != 0 {
		t.Fatalf("temporary files = %v", files)
	}
	if err := os.Remove(backup + ".gz"); err != nil {
		t.Fatal(err)
	}
	if err := opts.maintain(time.Now()); err != nil {
		t.Fatal(err)
	}
	wantMissing(t, backup)
	wantGzip(t, backup+".gz", "important")
	if err := opts.operations().compressBackup(backup, time.Time{}); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing source = %v", err)
	}
	opts.Path = filepath.Join(dir, "missing", "app.log")
	if err := opts.maintain(time.Now()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing directory = %v", err)
	}
}

func TestCloseIncludesOneFailurePerMaintenanceBatch(t *testing.T) {
	dir := t.TempDir()
	for _, day := range []string{"01", "02"} {
		path := filepath.Join(dir, "app-2026-12-"+day+"T00-00-00.000.log")
		put(t, path, "retain")
		if err := os.Mkdir(path+".gz", 0700); err != nil {
			t.Fatal(err)
		}
	}
	var g Group
	if err := openGroup(&g, []Config{{Type: "stderr"}, {Type: "file", Path: filepath.Join(dir, "app.log"), Compress: true, MaxAge: -1}}); err != nil {
		t.Fatal(err)
	}
	w := g.targets[1].writer.(*fileWriter)
	if _, err := w.Write([]byte("ok")); err != nil {
		t.Fatal(err)
	}
	err := g.Close()
	s := g.Stats()[1]
	if !errors.Is(err, os.ErrExist) || s.MaintenanceFailures != 1 || !errors.Is(err, s.LastMaintenanceError) || s.LastMaintenanceErrorAt.IsZero() {
		t.Fatalf("Close error = %v, stats = %+v", err, s)
	}
}
