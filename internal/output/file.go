package output

import (
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"time"
)

// Each destination can supply its own rotation and maintenance operations.
// They are fixed before the first write and shared with the worker.
type fileOps struct {
	open   func(string, int, os.FileMode) (*os.File, error)
	sync   func(*os.File) error
	rename func(string, string) error
	remove func(string) error
	gzip   func(io.Writer, io.Reader) error
}

func (o fileOptions) operations() fileOps {
	if o.ops != nil {
		return *o.ops
	}
	return fileOps{
		open: os.OpenFile, sync: (*os.File).Sync, rename: os.Rename,
		remove: os.Remove, gzip: writeGzip,
	}
}

const (
	defaultFileMaxSize    = 100
	defaultFileMaxBackups = 7
	defaultFileMaxAge     = 30
)

func openFile(opts fileOptions) (target, error) {
	if err := os.MkdirAll(filepath.Dir(opts.Path), 0755); err != nil {
		return target{}, err
	}
	w := newFileWriter(opts)
	return target{writer: w, closer: w}, nil
}

func normalizeFileConfig(cfg Config) Config {
	if cfg.MaxSize <= 0 {
		cfg.MaxSize = defaultFileMaxSize
	}
	if cfg.MaxBackups == 0 {
		cfg.MaxBackups = defaultFileMaxBackups
	} else if cfg.MaxBackups < 0 {
		cfg.MaxBackups = 0
	}
	if cfg.MaxAge == 0 {
		cfg.MaxAge = defaultFileMaxAge
	} else if cfg.MaxAge < 0 {
		cfg.MaxAge = 0
	}
	return cfg
}

// Group serializes writes and the runtime drains them before closing. The
// maintenance worker only receives immutable options and a scan notification.
type fileWriter struct {
	fileOptions
	now          func() time.Time
	file         *os.File
	createMode   os.FileMode // kept across retries after a successful rename
	size, limit  int64
	nextMidnight time.Time
	nextBackup   time.Time
	pending      chan time.Time
	done         chan struct{}
	closed       bool
}

func newFileWriter(opts fileOptions) *fileWriter {
	opts.Config = normalizeFileConfig(opts.Config)
	return &fileWriter{
		fileOptions: opts, now: time.Now, createMode: 0600,
		limit: min(int64(opts.MaxSize), math.MaxInt64>>20) << 20,
	}
}

func (w *fileWriter) Write(p []byte) (int, error) {
	if w.closed {
		return 0, os.ErrClosed
	}
	length := int64(len(p))
	if length > w.limit {
		return 0, fmt.Errorf("write length %d exceeds maximum file size %d", length, w.limit)
	}
	now := w.now().Local()
	if w.file == nil || w.size > w.limit-length || (w.RotateDaily && !now.Before(w.nextMidnight)) {
		if err := w.openOrRotate(now, length); err != nil {
			return 0, err
		}
	}
	n, err := w.file.Write(p)
	w.size += int64(n)
	return n, err
}

func (w *fileWriter) Sync() error {
	if w.file == nil {
		return nil
	}
	return w.operations().sync(w.file)
}

func (w *fileWriter) Close() error {
	if w.closed {
		return nil
	}
	w.closed = true
	var err error
	if w.file != nil {
		err = w.file.Close()
		w.file = nil
	}
	if w.pending != nil {
		close(w.pending)
		<-w.done
	}
	return err
}

// Coalesce requests. A scan visits all completed archives, including those
// produced while the previous pass was running.
func (w *fileWriter) schedule(now time.Time) {
	if !w.Compress && w.MaxAge == 0 && w.MaxBackups == 0 {
		return
	}
	if w.pending == nil {
		w.pending = make(chan time.Time, 1)
		w.done = make(chan struct{})
		go w.fileOptions.runMaintenance(w.pending, w.done)
	}
	// Only the serialized writer sends here. Replacing a pending timestamp
	// leaves room for the newest retention cutoff without waiting for a scan.
	select {
	case <-w.pending:
	default:
	}
	w.pending <- now
}
