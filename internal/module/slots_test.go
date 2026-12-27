package module

import (
	"context"
	"testing"
	"time"
)

func TestSlots(t *testing.T) {
	s := NewSlots(3, 2)
	a, ok := s.Try(1)
	b, ok2 := s.Try(1)
	if !ok || !ok2 {
		t.Fatal("two of three are for one person")
	}
	if _, ok := s.Try(1); ok {
		t.Fatal("one person has them all")
	}
	c, ok := s.Try(2)
	if !ok {
		t.Fatal("nothing left for someone else")
	}
	if _, ok := s.Try(3); ok {
		t.Fatal("more than there are")
	}
	ctx, stop := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer stop()
	if _, err := s.Take(ctx, 1); err == nil {
		t.Fatal("it didn't wait")
	}
	got := make(chan func())
	go func() {
		done, _ := s.Take(context.Background(), 1)
		got <- done
	}()
	a()
	(<-got)()
	b()
	c()
	if len(s.all) != 0 || len(s.by) != 0 {
		t.Fatal("something is left over", len(s.all), len(s.by))
	}
}
