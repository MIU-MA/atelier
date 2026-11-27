package scheduler

import (
	"context"
	"errors"
	"sync"
	"time"
)

const MinMemory = 250 * 1024 * 1024
const maxWaiting = 24

var ErrBusy = errors.New("slot queue is full")

type Metrics struct {
	Limit     int    `json:"limit"`
	Active    int    `json:"active"`
	Waiting   int    `json:"waiting"`
	Available uint64 `json:"available_bytes"`
	Low       bool   `json:"low_memory"`
}
type Slots struct {
	mu            sync.Mutex
	limit, active int
	next          uint64
	waiting       []uint64
	changed       chan struct{}
	memory        func() (uint64, error)
}

func New() *Slots { return newSlots(availableMemory) }
func newSlots(memory func() (uint64, error)) *Slots {
	return &Slots{limit: 1, changed: make(chan struct{}), memory: memory}
}
func (s *Slots) Set(limit int) error {
	if limit != 1 && limit != 2 {
		return errors.New("slot limit must be 1 or 2")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.limit = limit
	s.signal()
	return nil
}
func (s *Slots) signal() { close(s.changed); s.changed = make(chan struct{}) }
func (s *Slots) Metrics() Metrics {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.memory()
	return Metrics{s.limit, s.active, len(s.waiting), m, err != nil || m < MinMemory}
}
func (s *Slots) Acquire(ctx context.Context) (func(), error) {
	s.mu.Lock()
	if len(s.waiting) >= maxWaiting {
		s.mu.Unlock()
		return nil, ErrBusy
	}
	ticket := s.next
	s.next++
	s.waiting = append(s.waiting, ticket)
	timer := time.NewTicker(time.Second)
	defer timer.Stop()
	for {
		if err := ctx.Err(); err != nil {
			s.remove(ticket)
			s.mu.Unlock()
			return nil, err
		}
		if s.waiting[0] == ticket && s.active < s.limit {
			if m, err := s.memory(); err == nil && m >= MinMemory {
				s.active++
				s.remove(ticket)
				s.mu.Unlock()
				return sync.OnceFunc(func() { s.mu.Lock(); defer s.mu.Unlock(); s.active--; s.signal() }), nil
			}
		}
		changed := s.changed
		s.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-changed:
		case <-timer.C:
		}
		s.mu.Lock()
	}
}
func (s *Slots) remove(ticket uint64) {
	for i, t := range s.waiting {
		if t == ticket {
			s.waiting = append(s.waiting[:i], s.waiting[i+1:]...)
			break
		}
	}
	s.signal()
}
