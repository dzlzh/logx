package output

import (
	"errors"
	"fmt"
	"os"
	"time"
)

// openOrRotate runs on the first write, on rotation, and after a failed open.
// Never truncate the old file, even if opening its successor fails.
func (w *fileWriter) openOrRotate(now time.Time, length int64) error {
	ops := w.operations()
	rotate := w.file != nil
	if rotate {
		if err := ops.sync(w.file); err != nil {
			return err
		}
		err := w.file.Close()
		w.file = nil
		if err != nil {
			return err
		}
	}
	info, err := os.Lstat(w.Path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	w.size = 0
	if info != nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("log path %q is not a regular file", w.Path)
		}
		w.size = info.Size()
		stale := w.RotateDaily && !sameLocalDay(info.ModTime(), now)
		if rotate || stale || w.size > w.limit-length {
			name, err := w.backupPath(now)
			if err != nil {
				return err
			}
			if err := ops.rename(w.Path, name); err != nil {
				return err
			}
			w.createMode = info.Mode().Perm()
			w.size = 0
			info = nil
		}
	}
	flags := os.O_WRONLY | os.O_APPEND
	if info == nil {
		flags |= os.O_CREATE | os.O_EXCL
	}
	f, err := ops.open(w.Path, flags, w.createMode)
	if err != nil {
		return err
	}
	if info == nil && w.createMode != 0600 {
		// Restore permissions masked by umask when replacing an existing file.
		if err := f.Chmod(w.createMode); err != nil {
			return errors.Join(err, f.Close())
		}
	}
	w.file = f
	w.createMode = 0600
	if w.RotateDaily {
		w.nextMidnight = nextLocalMidnight(now)
	}
	w.schedule(now)
	return nil
}

// Keep timestamps increasing even if retention has already freed an earlier
// name in the same millisecond. Both forms of a backup reserve its timestamp.
func (w *fileWriter) backupPath(now time.Time) (string, error) {
	names := namesFor(w.Path)
	now = now.UTC()
	if now.Before(w.nextBackup) {
		now = w.nextBackup
	}
	for stamp := now; ; stamp = stamp.Add(time.Millisecond) {
		path := names.path(stamp.Format(backupLayout))
		if w.active[pathKey(path)] || w.active[pathKey(path+".gz")] {
			continue
		}
		if _, err := os.Lstat(path); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if _, err := os.Lstat(path + ".gz"); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		w.nextBackup = stamp.Truncate(time.Millisecond).Add(time.Millisecond)
		return path, nil
	}
}

func nextLocalMidnight(t time.Time) time.Time {
	t = t.Local()
	year, month, day := t.Date()
	return time.Date(year, month, day+1, 0, 0, 0, 0, t.Location())
}

func sameLocalDay(a, b time.Time) bool {
	ay, am, ad := a.Local().Date()
	by, bm, bd := b.Local().Date()
	return ay == by && am == bm && ad == bd
}
