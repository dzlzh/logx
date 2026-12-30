package output

import (
	"testing"
	"time"
)

func FuzzBackupName(f *testing.F) {
	for i, name := range []string{
		"app-2026-11-01T06-00-00.000Z.log.gz",
		"app-2026-11-01T01-30-00.000",
		"app-2026-11-01T01-30-00.000.gz.gz",
		"app.log-2026-11-01T06-00-00.000Z.gz",
		"app-2026-02-29T01-30-00.000.log",
		"../app-2026-11-01T01-30-00.000",
	} {
		f.Add(uint8(i), name)
	}
	files := []string{"app.log", "app", "app.gz", "app.log.gz"}
	f.Fuzz(func(t *testing.T, kind uint8, name string) {
		if len(name) > 256 {
			return
		}
		n := namesFor(files[int(kind)%len(files)])
		date, zipped := n.match(name)
		_, _, accepted := parseBackupTime(date, time.UTC)
		// Check the entire filename independently of the suffix splitter.
		valid := false
		for _, layout := range []string{backupLayout, legacyBackupLayout} {
			for _, extra := range []string{"", ".gz"} {
				full := n.prefix + layout + n.ext + extra
				if stamp, err := time.Parse(full, name); err == nil && stamp.Format(full) == name {
					valid = true
					if zipped != (extra != "") || n.path(date)+extra != name {
						t.Fatalf("backup did not round trip: %q", name)
					}
				}
			}
		}
		if accepted != valid {
			t.Fatalf("accepted=%t for %q", accepted, name)
		}
	})
}

func FuzzBackupTime(f *testing.F) {
	zones := []*time.Location{time.UTC}
	for _, name := range []string{"America/New_York", "Australia/Lord_Howe", "Asia/Shanghai"} {
		loc, err := time.LoadLocation(name)
		if err != nil {
			f.Fatal(err)
		}
		zones = append(zones, loc)
	}
	for i, date := range []string{"2026-11-01T06-00-00.000Z", "2026-11-01T01-30-00.000", "2026-04-05T01-45-00.000", "invalid"} {
		f.Add(uint8(i), date, int64(0))
	}
	f.Fuzz(func(t *testing.T, zone uint8, date string, delta int64) {
		if len(date) > 64 {
			return
		}
		loc := zones[int(zone)%len(zones)]
		if first, last, ok := parseBackupTime(date, loc); ok {
			layout := legacyBackupLayout
			if len(date) == len(backupLayout) {
				layout = backupLayout
			}
			if first.After(last) || first.Format(layout) != date || last.Format(layout) != date {
				t.Fatalf("invalid range for %q: [%v, %v]", date, first, last)
			}
		}
		// Cover millisecond instants on both sides of rollback transitions.
		instant := time.Date(2026, 11, 1, 6, 0, 0, 0, time.UTC).Add(time.Duration(delta).Truncate(time.Millisecond))
		for _, layout := range []string{legacyBackupLayout, backupLayout} {
			stamp := instant.In(loc)
			if layout == backupLayout {
				stamp = instant.UTC()
			}
			first, last, ok := parseBackupTime(stamp.Format(layout), loc)
			if !ok || (!first.Equal(instant) && !last.Equal(instant)) || (layout == backupLayout && !first.Equal(last)) {
				t.Fatalf("lost instant %v in %s [%v, %v]", instant, loc, first, last)
			}
		}
	})
}
