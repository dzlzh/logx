package logx

import (
	"log/slog"
	"time"

	"github.com/dzlzh/logx/internal/output"
)

// Config configures a Runtime. Its zero value writes JSON at INFO to stdout via zap.
type Config struct {
	Backend     string // "zap" or "native"
	Encoding    string // "json" or "text"
	Level       slog.Level
	Service     string
	Environment string
	Outputs     []OutputConfig
	RedactKeys  []string        // additional case-insensitive keys to hide
	Sampling    *SamplingConfig // nil disables sampling
}

// OutputConfig describes one destination. Rotation settings apply only to files.
type OutputConfig struct {
	Type        string // "stdout" (default), "stderr", or "file"
	Path        string
	MaxSize     int // MiB, default 100
	MaxBackups  int // default 7, negative disables the limit
	MaxAge      int // days, default 30, negative disables the limit
	Compress    bool
	RotateDaily bool // rotate on the first write of a new local day
}

// SamplingConfig limits repeated records by level and message in each window.
// Negative values are invalid.
type SamplingConfig struct {
	Window     time.Duration // default one second
	First      int           // keep this many occurrences, default 100
	Thereafter int           // keep every Nth subsequent occurrence, zero drops all subsequent occurrences
	MaxKeys    int           // default 4096, additional distinct messages pass through
}

func outputConfigs(outputs []OutputConfig) []output.Config {
	if len(outputs) == 0 {
		return []output.Config{{Type: "stdout"}}
	}
	configs := make([]output.Config, len(outputs))
	for i, cfg := range outputs {
		if cfg.Type == "" {
			cfg.Type = "stdout"
		}
		configs[i] = output.Config(cfg)
	}
	return configs
}
