package kubernetes

import (
	"sync"
	"time"

	"github.com/iamtelescope/telescope/internal/store"
)

type pollStats struct {
	mu            sync.Mutex
	watchFailures int64
	writeFailures int64
	lastEvent     time.Time
}

func (s *pollStats) event() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastEvent = time.Now().UTC()
}

func (s *pollStats) watchFailed() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.watchFailures++
}

func (s *pollStats) writeFailed() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writeFailures++
}

func (s *pollStats) take() (store.K8sCollectorCounters, bool) {
	if s == nil {
		return store.K8sCollectorCounters{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := store.K8sCollectorCounters{WatchFailures: s.watchFailures, WriteFailures: s.writeFailures}
	if !s.lastEvent.IsZero() {
		at := s.lastEvent
		out.LastEventAt = &at
	}
	s.watchFailures, s.writeFailures, s.lastEvent = 0, 0, time.Time{}
	return out, out.WatchFailures > 0 || out.WriteFailures > 0 || out.LastEventAt != nil
}

func (s *pollStats) putBack(c store.K8sCollectorCounters) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.watchFailures += c.WatchFailures
	s.writeFailures += c.WriteFailures
	if c.LastEventAt != nil && c.LastEventAt.After(s.lastEvent) {
		s.lastEvent = *c.LastEventAt
	}
}
