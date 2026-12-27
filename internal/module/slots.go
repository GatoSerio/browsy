package module

import (
	"context"
	"sync"
)

// Slots is room for heavy work: so many at one time, and no more than a part
// of them for one person, so that nobody can keep the others out.
type Slots struct {
	all  chan struct{}
	each int
	mu   sync.Mutex
	by   map[int64]*lane
}

type lane struct {
	room chan struct{}
	in   int // working or waiting
}

// NewSlots makes room for all, of which one person can have each.
func NewSlots(all, each int) *Slots {
	return &Slots{all: make(chan struct{}, all), each: each, by: map[int64]*lane{}}
}

func (s *Slots) enter(who int64) *lane {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.by[who]
	if l == nil {
		l = &lane{room: make(chan struct{}, s.each)}
		s.by[who] = l
	}
	l.in++
	return l
}

func (s *Slots) leave(who int64, l *lane) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l.in--; l.in == 0 {
		delete(s.by, who)
	}
}

// Take waits for room. Call done when the work is over.
func (s *Slots) Take(ctx context.Context, who int64) (done func(), err error) {
	l := s.enter(who)
	select {
	case l.room <- struct{}{}:
	case <-ctx.Done():
		s.leave(who, l)
		return nil, ctx.Err()
	}
	select {
	case s.all <- struct{}{}:
	case <-ctx.Done():
		<-l.room
		s.leave(who, l)
		return nil, ctx.Err()
	}
	return func() {
		<-s.all
		<-l.room
		s.leave(who, l)
	}, nil
}

// Try is Take for work that can be done without: it doesn't wait.
func (s *Slots) Try(who int64) (done func(), ok bool) {
	l := s.enter(who)
	select {
	case l.room <- struct{}{}:
	default:
		s.leave(who, l)
		return nil, false
	}
	select {
	case s.all <- struct{}{}:
	default:
		<-l.room
		s.leave(who, l)
		return nil, false
	}
	return func() {
		<-s.all
		<-l.room
		s.leave(who, l)
	}, true
}
