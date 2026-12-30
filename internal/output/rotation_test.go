package output

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"
)

func wantFileMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		// Windows reports ordinary writable files as 0666.
		want = 0666
	}
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("%q permissions = %o, want %o", path, got, want)
	}
}

func TestFileOutputRotationDefaults(t *testing.T) {
	cfg := normalizeFileConfig(Config{Type: "file"})

	if cfg.MaxSize != defaultFileMaxSize {
		t.Fatalf("MaxSize = %d, want %d", cfg.MaxSize, defaultFileMaxSize)
	}
	if cfg.MaxBackups != defaultFileMaxBackups {
		t.Fatalf("MaxBackups = %d, want %d", cfg.MaxBackups, defaultFileMaxBackups)
	}
	if cfg.MaxAge != defaultFileMaxAge {
		t.Fatalf("MaxAge = %d, want %d", cfg.MaxAge, defaultFileMaxAge)
	}
	if cfg.Compress {
		t.Fatalf("Compress = true, want false")
	}
}

func TestFileOutputNegativeRetentionMeansUnlimited(t *testing.T) {
	cfg := normalizeFileConfig(Config{
		Type:       "file",
		MaxBackups: -1,
		MaxAge:     -1,
	})

	if cfg.MaxBackups != 0 {
		t.Fatalf("MaxBackups = %d, want 0", cfg.MaxBackups)
	}
	if cfg.MaxAge != 0 {
		t.Fatalf("MaxAge = %d, want 0", cfg.MaxAge)
	}
}

func TestDailyRotationUsesCachedNextMidnight(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cached-daily.log")
	writer := newFileWriter(fileOptions{Config: Config{Path: path, RotateDaily: true, MaxBackups: -1, MaxAge: -1}})
	t.Cleanup(func() { _ = writer.Close() })

	now := time.Date(2026, 6, 10, 23, 0, 0, 0, time.Local)
	writer.now = func() time.Time { return now }

	if _, err := writer.Write([]byte("before midnight\n")); err != nil {
		t.Fatalf("Write() before midnight error = %v", err)
	}
	now = time.Date(2026, 6, 10, 23, 59, 0, 0, time.Local)
	if _, err := writer.Write([]byte("still before midnight\n")); err != nil {
		t.Fatalf("Write() still before midnight error = %v", err)
	}

	if backups := dailyBackups(t, dir, "cached-daily-*.log"); len(backups) != 0 {
		t.Fatalf("backup count before midnight = %d, want 0 (%v)", len(backups), backups)
	}

	now = time.Date(2026, 6, 11, 0, 0, 0, 0, time.Local)
	if _, err := writer.Write([]byte("after midnight\n")); err != nil {
		t.Fatalf("Write() after midnight error = %v", err)
	}
	now = time.Date(2026, 6, 11, 12, 0, 0, 0, time.Local)
	if _, err := writer.Write([]byte("same day\n")); err != nil {
		t.Fatalf("Write() same day error = %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	backups := dailyBackups(t, dir, "cached-daily-*.log")
	if len(backups) != 1 {
		t.Fatalf("backup count after midnight = %d, want 1 (%v)", len(backups), backups)
	}
	backup, err := os.ReadFile(backups[0])
	if err != nil {
		t.Fatalf("ReadFile(%q) error = %v", backups[0], err)
	}
	if got := string(backup); got != "before midnight\nstill before midnight\n" {
		t.Fatalf("backup content = %q", got)
	}
	current, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%q) error = %v", path, err)
	}
	if got := string(current); got != "after midnight\nsame day\n" {
		t.Fatalf("current content = %q", got)
	}
}

func dailyBackups(t *testing.T, dir, pattern string) []string {
	t.Helper()

	backups, err := filepath.Glob(filepath.Join(dir, pattern))
	if err != nil {
		t.Fatalf("Glob() error = %v", err)
	}
	return backups
}

func TestGroupOpensAndRotatesFileBySize(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested")
	path := filepath.Join(dir, "app.log")
	var g Group
	if err := openGroup(&g, []Config{{Type: "file", Path: path, MaxSize: 1, RotateDaily: true}}); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Write(make([]byte, 1<<20)); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Write([]byte("next\n")); err != nil {
		t.Fatal(err)
	}
	if err := g.Close(); err != nil {
		t.Fatal(err)
	}
	backups := dailyBackups(t, dir, "app-*.log")
	if len(backups) != 1 {
		t.Fatalf("backups = %v", backups)
	}
	if stat, err := os.Stat(backups[0]); err != nil || stat.Size() != 1<<20 {
		t.Fatalf("backup = %v, %v", stat, err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "next\n" {
		t.Fatalf("current file has %d bytes, err = %v", len(data), err)
	}
}

func TestSizeAndMidnightRotateOnce(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	w := newFileWriter(fileOptions{Config: Config{Path: path, MaxAge: -1, MaxBackups: -1, RotateDaily: true}})
	defer w.Close()
	now := time.Date(2026, 12, 1, 23, 59, 59, 0, time.Local)
	w.now = func() time.Time { return now }
	w.limit = 3
	if _, err := w.Write([]byte("old")); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Second)
	if _, err := w.Write([]byte("new")); err != nil {
		t.Fatal(err)
	}
	files := dailyBackups(t, dir, "app-*.log")
	if len(files) != 1 {
		t.Fatalf("backups = %v", files)
	}
	wantFile(t, files[0], "old")
	wantFile(t, path, "new")
}

func TestFirstDayCheckRetriesAfterStatFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	writer := newFileWriter(fileOptions{Config: Config{Path: path, RotateDaily: true, MaxBackups: -1, MaxAge: -1}})
	t.Cleanup(func() { _ = writer.Close() })

	// Force Stat to fail by putting a regular file in the parent position.
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	writer.Path = filepath.Join(path, "blocked")
	if _, err := writer.Write([]byte("lost\n")); err == nil {
		t.Fatal("expected stat error")
	}
	writer.Path = path
	yesterday := time.Now().AddDate(0, 0, -1)
	if err := os.Chtimes(path, yesterday, yesterday); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write([]byte("today\n")); err != nil {
		t.Fatal(err)
	}
	if backups := dailyBackups(t, dir, "app-*.log"); len(backups) != 1 {
		t.Fatalf("old file was not rotated after recovery, backups = %v", backups)
	}
}

func TestRotationCollisionAndPermissions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	put(t, path, "ab")
	if err := os.Chmod(path, 0640); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.Local)
	backup := func(ms int) string {
		return filepath.Join(dir, "app-"+now.UTC().Add(time.Duration(ms)*time.Millisecond).Format(backupLayout)+".log")
	}
	put(t, backup(0), "legacy")
	put(t, backup(1)+".gz", "legacy gzip")
	w := newFileWriter(fileOptions{Config: Config{Path: path, MaxAge: -1, MaxBackups: -1}, active: activePaths{pathKey(backup(2)): true}})
	w.now = func() time.Time { return now }
	w.limit = 4
	for _, s := range []string{"cd", "2222", "3333"} {
		if _, err := w.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	wantFile(t, backup(0), "legacy")
	wantFile(t, backup(1)+".gz", "legacy gzip")
	wantMissing(t, backup(2))
	wantFile(t, backup(3), "abcd")
	wantFile(t, backup(4), "2222")
	wantFile(t, path, "3333")
	wantFileMode(t, path, 0640)
}

func TestRetentionAfterSameMillisecondRotations(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	w := newFileWriter(fileOptions{Config: Config{Path: path, MaxAge: -1, MaxBackups: -1}})
	defer w.Close()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.Local)
	w.now = func() time.Time { return now }
	w.limit = 1
	// Run each pass synchronously to free the oldest timestamp before the
	// next rotation while keeping the clock fixed.
	cleanup := w.fileOptions
	cleanup.MaxBackups = 1
	for _, s := range []string{"a", "b", "c", "d"} {
		if _, err := w.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
		if err := cleanup.maintain(now); err != nil {
			t.Fatal(err)
		}
	}
	files := dailyBackups(t, dir, "app-*.log")
	if len(files) != 1 {
		t.Fatalf("backups = %v", files)
	}
	wantFile(t, files[0], "c")
	wantFile(t, path, "d")
}

func TestOpenAndRotateRetry(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "app.log")
	w := newFileWriter(fileOptions{Config: Config{Path: path, MaxAge: -1, MaxBackups: -1}})
	w.limit = 3
	defer w.Close()
	if err := w.Sync(); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("abc")); err == nil {
		t.Fatal("opened before parent existed")
	}
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("abc")); err == nil {
		t.Fatal("opened a directory as a file")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("toolong")); err == nil {
		t.Fatal("oversize record accepted")
	}
	wantMissing(t, path)
	if _, err := w.Write([]byte("abc")); err != nil {
		t.Fatal(err)
	}
	wantFileMode(t, path, 0600)

	// Trigger a rotation failure, then restore access to the active file.
	moved := filepath.Join(dir, "moved")
	const sharingViolation = syscall.Errno(32)
	if err := os.Rename(filepath.Dir(path), moved); err == nil {
		if _, err := w.Write([]byte("new")); err == nil {
			t.Fatal("expected rotation error")
		}
		wantFile(t, filepath.Join(moved, "app.log"), "abc")
		if err := os.Rename(moved, filepath.Dir(path)); err != nil {
			t.Fatal(err)
		}
	} else if runtime.GOOS == "windows" && (errors.Is(err, os.ErrPermission) || errors.Is(err, sharingViolation)) {
		t.Logf("moving a directory with an open file is unavailable: %v", err)
		wantFile(t, path, "abc")
	} else {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("new")); err != nil {
		t.Fatal(err)
	}
	wantFile(t, path, "new")
	files := dailyBackups(t, filepath.Dir(path), "app-*.log")
	if len(files) != 1 {
		t.Fatalf("missing old contents after retry: %v", files)
	}
	wantFile(t, files[0], "abc")
}
