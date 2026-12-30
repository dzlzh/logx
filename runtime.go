// Package logx builds structured slog loggers with shared filtering, redaction
// and synchronous output to one or more destinations.
package logx

import (
	"log/slog"
	"sync"
	"time"

	"github.com/dzlzh/logx/internal/backend"
	"github.com/dzlzh/logx/internal/output"
)

// Runtime owns a logger and its destinations. Construct it with New or MustNew.
type Runtime struct {
	logger  *slog.Logger
	state   handlerState
	outputs output.Group
	close   func() error
}

// OutputStats describes one destination since New, in Config.Outputs order.
// A successful write does not clear the most recent failure.
type OutputStats struct {
	Index       int
	Type        string
	Path        string
	Writes      uint64 // successful writes
	Failures    uint64
	LastError   error
	LastErrorAt time.Time

	MaintenanceFailures    uint64 // failed cleanup or compression batches
	LastMaintenanceError   error
	LastMaintenanceErrorAt time.Time
}

// New builds a logging runtime without changing slog.Default.
func New(cfg Config) (*Runtime, error) {
	if cfg.Backend == "" {
		cfg.Backend = "zap"
	}
	if cfg.Encoding == "" {
		cfg.Encoding = "json"
	}
	sampler, err := newSampler(cfg.Sampling)
	if err != nil {
		return nil, err
	}

	destinations, err := output.Prepare(outputConfigs(cfg.Outputs))
	if err != nil {
		return nil, err
	}

	// Bind the encoder to the group before opening any destinations so a bad
	// backend or encoding cannot leave filesystem side effects.
	rt := &Runtime{}
	encoder, err := backend.New(cfg.Backend, cfg.Encoding, &rt.outputs)
	if err != nil {
		return nil, err
	}
	if err := destinations.Open(&rt.outputs); err != nil {
		return nil, err
	}

	rt.state.level.Set(cfg.Level)
	rt.state.sampler = sampler
	rt.state.redactor = newRedactor(cfg.RedactKeys)
	logger := slog.New(&handler{state: &rt.state, next: encoder})
	if cfg.Service != "" {
		logger = logger.With(slog.String("service", cfg.Service))
	}
	if cfg.Environment != "" {
		logger = logger.With(slog.String("env", cfg.Environment))
	}
	rt.logger = logger
	rt.close = sync.OnceValue(func() error {
		rt.state.closed.Store(true)
		rt.state.active.Lock()
		defer rt.state.active.Unlock()
		return rt.outputs.Close()
	})
	return rt, nil
}

// MustNew is like New but panics on error.
func MustNew(cfg Config) *Runtime {
	rt, err := New(cfg)
	if err != nil {
		panic(err)
	}
	return rt
}

// Logger returns the configured slog logger.
func (rt *Runtime) Logger() *slog.Logger { return rt.logger }

// Level returns the current minimum log level.
func (rt *Runtime) Level() slog.Level { return rt.state.level.Level() }

// SetLevel changes the minimum level for this logger and its derived loggers.
func (rt *Runtime) SetLevel(level slog.Level) { rt.state.level.Set(level) }

// OutputStats returns a snapshot that the caller can modify independently.
func (rt *Runtime) OutputStats() []OutputStats {
	stats := rt.outputs.Stats()
	result := make([]OutputStats, len(stats))
	for i, s := range stats {
		result[i] = OutputStats(s)
	}
	return result
}

// Close drains records admitted to the backend and waits for file maintenance.
// Records still resolving attributes are discarded. Repeated calls return the
// same result, including write, maintenance, sync, and close failures.
func (rt *Runtime) Close() error {
	if rt == nil || rt.close == nil {
		return nil
	}
	return rt.close()
}
