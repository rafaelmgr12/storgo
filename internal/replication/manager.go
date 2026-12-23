// Package replication reconciles one explicitly configured source with a
// local object store. The store itself records completed downloads.
package replication

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

var (
	ErrIdentity = errors.New("unexpected source identity")
	ErrProtocol = errors.New("invalid catalog response")
)

type Page struct {
	IDs  []string
	Next string
}

// Source validates the identity and each complete page before returning it.
// A successful Fetch includes verified publication in the local store.
type Source interface {
	List(context.Context, string) (Page, error)
	Fetch(context.Context, string) error
}
type Local interface {
	Has(string) (bool, error)
}

type Manager struct {
	source Source
	local  Local
	log    *slog.Logger
	wait   func(context.Context, time.Duration)
}

func New(source Source, local Local, log *slog.Logger) *Manager {
	if log == nil {
		log = slog.Default()
	}
	return &Manager{source: source, local: local, log: log, wait: wait}
}

func wait(ctx context.Context, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

// Run is synchronous. One timer starts after each complete scan or failure.
func (m *Manager) Run(ctx context.Context) {
	for ctx.Err() == nil {
		start := time.Now()
		s := m.cycle(ctx)
		m.log.Info("pull_cycle", "outcome", s.outcome, "duration_ms", time.Since(start).Milliseconds(),
			"pages", s.pages, "advertised", s.advertised, "present", s.present,
			"received", s.received, "failed", s.failed, "first_error", s.first)
		if ctx.Err() == nil {
			m.wait(ctx, 30*time.Second)
		}
	}
}

type summary struct {
	outcome, first                               string
	pages, advertised, present, received, failed int
}

func (s *summary) record(class string) {
	if s.first == "none" {
		s.first = class
	}
	s.outcome = "partial"
}
func (s *summary) interrupt() summary {
	s.record("canceled")
	s.outcome = "interrupted"
	return *s
}

func (m *Manager) cycle(ctx context.Context) summary {
	s := summary{outcome: "complete", first: "none"}
	after := ""
	for {
		if ctx.Err() != nil {
			return s.interrupt()
		}
		p, err := m.source.List(ctx, after)
		if ctx.Err() != nil {
			return s.interrupt()
		}
		if err != nil {
			switch {
			case errors.Is(err, ErrIdentity):
				s.record("identity")
			case errors.Is(err, ErrProtocol):
				s.record("protocol")
			default:
				s.record("network")
			}
			if s.pages == 0 {
				s.outcome = "unavailable"
			}
			return s
		}
		s.pages++
		s.advertised += len(p.IDs)
		for _, id := range p.IDs {
			if ctx.Err() != nil {
				return s.interrupt()
			}
			ok, err := m.local.Has(id)
			if ctx.Err() != nil {
				return s.interrupt()
			}
			if err != nil {
				s.failed++
				s.record("local")
				continue
			}
			if ok {
				s.present++
				continue
			}
			err = m.source.Fetch(ctx, id)
			switch {
			case err == nil:
				s.received++
			case ctx.Err() != nil:
				return s.interrupt()
			case errors.Is(err, ErrIdentity):
				s.failed++
				s.record("identity")
				return s
			default:
				s.failed++
				s.record("transfer")
			}
		}
		if ctx.Err() != nil {
			return s.interrupt()
		}
		if p.Next == "" {
			return s
		}
		after = p.Next
	}
}
