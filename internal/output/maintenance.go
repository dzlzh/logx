package output

import (
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"time"
)

func (o fileOptions) runMaintenance(pending <-chan time.Time, done chan<- struct{}) {
	defer close(done)
	for now := range pending {
		if err := o.maintain(now); err != nil {
			o.report(err)
		}
	}
}

// A backup can have both forms after an interrupted compression. Apply the
// retention limits once to the pair and never replace a pre-existing gzip.
type backup struct {
	path              string
	first, last       time.Time
	plain, compressed os.DirEntry
	sourceModTime     time.Time // preserved when compressing a repeated local time
}

// A modification time is useful only if it identifies one of the two
// possible instants at filename precision. Copies may have unrelated mtimes.
func (b *backup) resolveTime() error {
	if b.first.Equal(b.last) {
		return nil
	}
	var match time.Time
	for _, entry := range []os.DirEntry{b.plain, b.compressed} {
		if entry == nil {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if b.compressed == nil {
			b.sourceModTime = info.ModTime()
		}
		mod := info.ModTime().Truncate(time.Millisecond)
		if !mod.Equal(b.first) && !mod.Equal(b.last) {
			continue
		}
		if !match.IsZero() && !match.Equal(mod) {
			return nil // Conflicting evidence. Keep the full range.
		}
		match = mod
	}
	if !match.IsZero() {
		b.first, b.last = match, match
	}
	return nil
}

func (o fileOptions) backups(local *time.Location) ([]*backup, error) {
	names := namesFor(o.Path)
	entries, err := os.ReadDir(names.dir)
	if err != nil {
		return nil, err
	}
	byName := make(map[string]*backup)
	var files []*backup
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		date, compressed := names.match(entry.Name())
		if date == "" {
			continue
		}
		b := byName[date]
		if b == nil {
			first, last, ok := parseBackupTime(date, local)
			if !ok {
				continue
			}
			path := names.path(date)
			if o.active[pathKey(path)] || o.active[pathKey(path+".gz")] {
				continue
			}
			b = &backup{path: path, first: first, last: last}
			byName[date] = b
			files = append(files, b)
		}
		if compressed {
			b.compressed = entry
		} else {
			b.plain = entry
		}
	}
	for _, b := range files {
		if err := b.resolveTime(); err != nil {
			return nil, err
		}
	}
	return files, nil
}

func (o fileOptions) maintain(now time.Time) error {
	files, err := o.backups(now.Location())
	if err != nil {
		return err
	}
	var cutoff time.Time
	if o.MaxAge > 0 {
		const day = 24 * time.Hour
		cutoff = now.Add(-time.Duration(min(int64(o.MaxAge), math.MaxInt64/int64(day))) * day)
	}
	// Only delete by count when at least N other backups are definitely
	// newer than the candidate, even at its latest possible instant.
	if o.MaxBackups > 0 && len(files) > o.MaxBackups {
		slices.SortFunc(files, func(a, b *backup) int { return b.first.Compare(a.first) })
		if byCount := files[o.MaxBackups-1].first; byCount.After(cutoff) {
			cutoff = byCount
		}
	}
	var errs []error
	ops := o.operations()
	for _, b := range files {
		if !cutoff.IsZero() && b.last.Before(cutoff) {
			if b.plain != nil {
				errs = append(errs, ops.remove(b.path))
			}
			if b.compressed != nil {
				errs = append(errs, ops.remove(b.path+".gz"))
			}
		} else if o.Compress && b.plain != nil && b.compressed == nil {
			if err := ops.compressBackup(b.path, b.sourceModTime); err != nil {
				errs = append(errs, fmt.Errorf("compress %q: %w", b.path, err))
			}
		}
	}
	return errors.Join(errs...)
}

func writeGzip(dst io.Writer, src io.Reader) error {
	gz := gzip.NewWriter(dst)
	_, err := io.Copy(gz, src)
	return errors.Join(err, gz.Close())
}

// Publish a complete gzip in the same directory before removing its source.
func (ops fileOps) compressBackup(path string, sourceModTime time.Time) error {
	src, err := os.Open(path)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".logx-*.tmp")
	if err != nil {
		return errors.Join(err, src.Close())
	}
	defer os.Remove(tmp.Name())
	if err := errors.Join(ops.gzip(tmp, src), src.Close(), ops.sync(tmp), tmp.Close()); err != nil {
		return err
	}
	// Preserve the evidence used to disambiguate legacy times on later scans.
	if !sourceModTime.IsZero() {
		if err := os.Chtimes(tmp.Name(), sourceModTime, sourceModTime); err != nil {
			return err
		}
	}
	dst := path + ".gz"
	if _, err := os.Lstat(dst); err == nil {
		return fmt.Errorf("%s: %w", dst, os.ErrExist)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := ops.rename(tmp.Name(), dst); err != nil {
		return err
	}
	return ops.remove(path)
}
