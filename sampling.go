package logx

import (
	"errors"
	"hash/maphash"
	"log/slog"
	"sync"
	"time"
)

// Store a fixed-size digest so a long message cannot pin its backing string.
type sampleKey struct {
	level  slog.Level
	digest uint64
}

type sampler struct {
	cfg  SamplingConfig
	seed maphash.Seed

	mu      sync.Mutex
	resetAt time.Time
	counts  map[sampleKey]uint64
}

func newSampler(cfg *SamplingConfig) (*sampler, error) {
	if cfg == nil {
		return nil, nil
	}
	c := *cfg
	if c.Window < 0 || c.First < 0 || c.Thereafter < 0 || c.MaxKeys < 0 {
		return nil, errors.New("sampling parameters must be non-negative")
	}
	if c.Window == 0 {
		c.Window = time.Second
	}
	if c.First == 0 {
		c.First = 100
	}
	if c.MaxKeys == 0 {
		c.MaxKeys = 4096
	}
	return &sampler{cfg: c, seed: maphash.MakeSeed(), counts: make(map[sampleKey]uint64)}, nil
}

func (s *sampler) keep(level slog.Level, message string, now time.Time) bool {
	key := sampleKey{level: level, digest: maphash.String(s.seed, message)}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !now.Before(s.resetAt) {
		clear(s.counts)
		s.resetAt = now.Add(s.cfg.Window)
	}
	count, known := s.counts[key]
	if !known && len(s.counts) >= s.cfg.MaxKeys {
		return true
	}
	count++
	s.counts[key] = count
	first := uint64(s.cfg.First)
	return count <= first || (s.cfg.Thereafter > 0 && (count-first)%uint64(s.cfg.Thereafter) == 0)
}
