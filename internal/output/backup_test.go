package output

import (
	"os"
	"path/filepath"
	"testing"
	"time"
	_ "time/tzdata"
)

func newYork(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func TestBackupTimeRange(t *testing.T) {
	ny := newYork(t)
	fold := time.Date(2026, 11, 1, 5, 30, 0, 0, time.UTC)
	for _, test := range []struct {
		date        string
		first, last time.Time
	}{
		{"2026-11-01T01-30-00.000", fold, fold.Add(time.Hour)},
		{"2026-11-01T05-30-00.000Z", fold, fold},
		{"2026-11-01T00-30-00.000", fold.Add(-time.Hour), fold.Add(-time.Hour)},
		{"2026-11-01T02-30-00.000", fold.Add(2 * time.Hour), fold.Add(2 * time.Hour)},
	} {
		first, last, ok := parseBackupTime(test.date, ny)
		if !ok || !first.Equal(test.first) || !last.Equal(test.last) {
			t.Errorf("%s: got [%v,%v], want [%v,%v]", test.date, first, last, test.first, test.last)
		}
	}
	for _, invalid := range []string{"2026-03-08T02-30-00.000", "2026-01-01T01-30-00.000X", "2026-01-01T01-30-00,000Z", "short"} {
		if _, _, ok := parseBackupTime(invalid, ny); ok {
			t.Errorf("accepted invalid local time or backup name %q", invalid)
		}
	}
}

func TestHalfHourRollbackRange(t *testing.T) {
	loc, err := time.LoadLocation("Australia/Lord_Howe")
	if err != nil {
		t.Fatal(err)
	}
	first, last, ok := parseBackupTime("2026-04-05T01-45-00.000", loc)
	early := time.Date(2026, 4, 4, 14, 45, 0, 0, time.UTC)
	if !ok || !first.Equal(early) || !last.Equal(early.Add(30*time.Minute)) {
		t.Fatalf("unexpected range [%v,%v]", first, last)
	}
}

func TestUTCRotationDuringFallback(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	w := newFileWriter(fileOptions{Config: Config{Path: path, MaxAge: -1, MaxBackups: -1}})
	defer w.Close()
	w.limit = 1
	now := time.Date(2026, 11, 1, 5, 58, 0, 0, time.UTC).In(newYork(t))
	w.now = func() time.Time { return now }
	for _, value := range []string{"a", "b", "c"} {
		if _, err := w.Write([]byte(value)); err != nil {
			t.Fatal(err)
		}
		now = now.Add(time.Minute)
	}
	early := filepath.Join(dir, "app-2026-11-01T05-59-00.000Z.log")
	late := filepath.Join(dir, "app-2026-11-01T06-00-00.000Z.log")
	wantFile(t, early, "a")
	wantFile(t, late, "b")
	cleanup := w.fileOptions
	cleanup.MaxBackups = 1
	if err := cleanup.maintain(now); err != nil {
		t.Fatal(err)
	}
	wantMissing(t, early)
	wantFile(t, late, "b")
	wantFile(t, path, "c")
}

func putAt(t *testing.T, path string, stamp time.Time) {
	t.Helper()
	put(t, path, "history")
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
}

func TestConservativeLegacyRetention(t *testing.T) {
	ny := newYork(t)
	first := time.Date(2026, 11, 1, 5, 30, 0, 0, time.UTC)
	last := first.Add(time.Hour)
	// The cutoff falls between the two possible instants for 01:30.
	now := first.Add(24*time.Hour + 30*time.Minute).In(ny)
	for _, mode := range []string{"count", "age", "conflicting copies"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			opts := fileOptions{Config: Config{Path: filepath.Join(dir, "app.log"), MaxBackups: 1}}
			legacy := filepath.Join(dir, "app-2026-11-01T01-30-00.000.log")
			between := filepath.Join(dir, "app-2026-11-01T06-00-00.000Z.log")
			old := filepath.Join(dir, "app-2026-11-01T04-00-00.000Z.log.gz")
			putAt(t, legacy, now) // copied file with an unrelated mtime
			put(t, between, "between")
			put(t, old, "old")
			switch mode {
			case "age":
				opts.MaxBackups, opts.MaxAge = 0, 1
			case "conflicting copies":
				putAt(t, legacy, first)
				putAt(t, legacy+".gz", last)
			}
			if err := opts.maintain(now); err != nil {
				t.Fatal(err)
			}
			wantMissing(t, old)
			wantFile(t, between, "between")
			wantFile(t, legacy, "history")
			if mode == "conflicting copies" {
				wantFile(t, legacy+".gz", "history")
			}

			// Once either limit is unambiguously exceeded, cleanup resumes.
			put(t, filepath.Join(dir, "app-2026-11-01T07-00-00.000Z.log"), "latest")
			if err := opts.maintain(now.Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
			wantMissing(t, legacy)
			wantMissing(t, legacy+".gz")
			wantMissing(t, between)
		})
	}
}

func TestLegacyTimeSurvivesCompression(t *testing.T) {
	dir := t.TempDir()
	opts := fileOptions{Config: Config{Path: filepath.Join(dir, "app.log"), Compress: true}}
	first := time.Date(2026, 11, 1, 5, 30, 0, 0, time.UTC)
	now := first.Add(3 * time.Hour).In(newYork(t))
	legacy := filepath.Join(dir, "app-2026-11-01T01-30-00.000.log")
	putAt(t, legacy, first)
	if err := opts.maintain(now); err != nil {
		t.Fatal(err)
	}
	wantGzip(t, legacy+".gz", "history")
	newer := filepath.Join(dir, "app-2026-11-01T06-00-00.000Z.log")
	put(t, newer, "newer")
	opts.MaxBackups = 1
	if err := opts.maintain(now); err != nil {
		t.Fatal(err)
	}
	wantMissing(t, legacy+".gz")
	wantGzip(t, newer+".gz", "newer")
}
