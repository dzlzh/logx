package output

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"time"
)

// Write attempts every destination, even after a failure. The byte count
// represents the common prefix accepted by all destinations.
func (g *Group) Write(p []byte) (int, error) {
	g.writeMu.Lock()
	defer g.writeMu.Unlock()

	written := len(p)
	var errs []error
	for i, t := range g.targets {
		n, err := t.writer.Write(p)
		written = min(written, n)
		if err == nil && n != len(p) {
			err = io.ErrShortWrite
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("output %d: %w", i, err))
		}
		g.record(i, err)
	}
	return written, errors.Join(errs...)
}

func (g *Group) record(index int, err error) {
	g.statsMu.Lock()
	defer g.statsMu.Unlock()
	s := &g.stats[index]
	if err == nil {
		s.Writes++
		return
	}
	s.Failures++
	s.LastError = err
	s.LastErrorAt = time.Now()
}

// Stats returns a snapshot in configuration order.
func (g *Group) Stats() []Stats {
	g.statsMu.Lock()
	defer g.statsMu.Unlock()
	return slices.Clone(g.stats)
}
