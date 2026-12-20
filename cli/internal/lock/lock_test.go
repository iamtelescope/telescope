package lock

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestOneHolderAtATime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.lock")
	first, err := Acquire(context.Background(), path, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Acquire(context.Background(), path, 50*time.Millisecond); !errors.Is(err, ErrTimeout) {
		t.Fatalf("second holder: %v", err)
	}
	released := make(chan struct{})
	go func() {
		time.Sleep(50 * time.Millisecond)
		_ = first.Release()
		close(released)
	}()
	second, err := Acquire(context.Background(), path, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	<-released
	_ = second.Release()
}
