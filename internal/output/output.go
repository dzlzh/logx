// Package output owns the destinations used by one logx runtime.
package output

import (
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"
)

type Config struct {
	Type        string
	Path        string
	MaxSize     int
	MaxBackups  int
	MaxAge      int
	Compress    bool
	RotateDaily bool
}

type Stats struct {
	Index                  int
	Type                   string
	Path                   string
	Writes                 uint64
	Failures               uint64
	LastError              error
	LastErrorAt            time.Time
	MaintenanceFailures    uint64
	LastMaintenanceError   error
	LastMaintenanceErrorAt time.Time
}

type target struct {
	writer io.Writer
	closer io.Closer // nil for process-owned streams
}

type syncer interface {
	Sync() error
}

// Group writes one encoded record to all targets in configuration order.
type Group struct {
	writeMu sync.Mutex
	targets []target

	// Readers can obtain stats even if one destination is blocked.
	statsMu sync.Mutex
	stats   []Stats
}

type fileOptions struct {
	Config
	active activePaths
	report func(error)
	ops    *fileOps
}

// Open binds the destinations to a new group, rolling back on failure.
func (d Destinations) Open(g *Group) error {
	return d.open(g, openFile)
}

func (d Destinations) open(g *Group, create func(fileOptions) (target, error)) error {
	g.targets = make([]target, 0, len(d.configs))
	g.stats = make([]Stats, len(d.configs))
	for i, cfg := range d.configs {
		g.stats[i] = Stats{Index: i, Type: cfg.Type, Path: cfg.Path}
		var t target
		switch cfg.Type {
		case "stdout":
			t.writer = os.Stdout
		case "stderr":
			t.writer = os.Stderr
		case "file":
			opts := fileOptions{Config: cfg, active: d.active, report: g.maintenanceReporter(i)}
			opts.Path = d.paths[i]
			var err error
			t, err = create(opts)
			if err != nil {
				return errors.Join(fmt.Errorf("output %d: %w", i, err), g.Close())
			}
		}
		g.targets = append(g.targets, t)
	}
	return nil
}

func (g *Group) maintenanceReporter(index int) func(error) {
	return func(err error) {
		g.statsMu.Lock()
		defer g.statsMu.Unlock()
		s := &g.stats[index]
		s.MaintenanceFailures++
		s.LastMaintenanceError = err
		s.LastMaintenanceErrorAt = time.Now()
	}
}

// Close runs once, after the runtime has drained calls to Handle.
func (g *Group) Close() error {
	var errs []error
	for i, t := range g.targets {
		if t.closer == nil {
			continue
		}
		if s, ok := t.writer.(syncer); ok {
			if err := s.Sync(); err != nil {
				errs = append(errs, fmt.Errorf("output %d sync: %w", i, err))
			}
		}
		if err := t.closer.Close(); err != nil {
			errs = append(errs, fmt.Errorf("output %d close: %w", i, err))
		}
	}
	// All maintenance workers have finished reporting at this point.
	for i, s := range g.stats {
		if s.Failures > 0 {
			errs = append(errs, fmt.Errorf("output %d: %d failed writes, last error: %w", i, s.Failures, s.LastError))
		}
		if s.MaintenanceFailures > 0 {
			errs = append(errs, fmt.Errorf("output %d: %d failed maintenance runs, last error: %w", i, s.MaintenanceFailures, s.LastMaintenanceError))
		}
	}
	return errors.Join(errs...)
}
