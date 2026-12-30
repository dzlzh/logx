package output

import (
	"path/filepath"
	"strings"
	"time"
)

const (
	legacyBackupLayout = "2006-01-02T15-04-05.000"
	backupLayout       = legacyBackupLayout + "Z"
)

// Rotation, retention and validation must agree on which files belong to
// each output, including compressed backups left by previous configurations.
type backupNames struct {
	dir, prefix, ext string
}

func namesFor(path string) backupNames {
	dir, base := filepath.Split(path)
	ext := filepath.Ext(base)
	return backupNames{dir: dir, prefix: strings.TrimSuffix(base, ext) + "-", ext: ext}
}

func (n backupNames) overlaps(other backupNames) bool {
	return n.dir == other.dir && n.prefix == other.prefix &&
		(n.ext == other.ext || n.ext == other.ext+".gz" || n.ext+".gz" == other.ext)
}

func (n backupNames) path(date string) string {
	return filepath.Join(n.dir, n.prefix+date+n.ext)
}

func (n backupNames) match(name string) (date string, compressed bool) {
	part, ok := strings.CutPrefix(name, n.prefix)
	if !ok {
		return "", false
	}
	if date, ok := strings.CutSuffix(part, n.ext+".gz"); ok {
		return date, true
	}
	if date, ok := strings.CutSuffix(part, n.ext); ok {
		return date, false
	}
	return "", false
}

// parseBackupTime returns the range of possible instants for a timestamp.
// A local wall clock reading can occur twice when the UTC offset decreases.
func parseBackupTime(date string, local *time.Location) (first, last time.Time, ok bool) {
	layout, zone := legacyBackupLayout, local
	if len(date) == len(backupLayout) {
		layout, zone = backupLayout, time.UTC
	} else if len(date) != len(legacyBackupLayout) {
		return time.Time{}, time.Time{}, false
	}
	t, err := time.ParseInLocation(layout, date, zone)
	if err != nil || t.Format(layout) != date {
		return time.Time{}, time.Time{}, false
	}
	if zone == time.UTC {
		return t, t, true
	}

	// ParseInLocation can pick either side of a transition. Try the adjacent
	// offsets, verifying the wall time rather than assuming a one-hour change.
	_, offset := t.Zone()
	start, end := t.ZoneBounds()
	for _, boundary := range []time.Time{start, end} {
		if boundary.IsZero() {
			continue
		}
		if boundary.Equal(start) {
			boundary = start.Add(-time.Nanosecond)
		}
		_, adjacent := boundary.Zone()
		if adjacent == offset {
			continue
		}
		other := t.Add(time.Duration(offset-adjacent) * time.Second)
		if other.Format(layout) != date {
			continue
		}
		if other.Before(t) {
			return other, t, true
		}
		return t, other, true
	}
	return t, t, true
}
