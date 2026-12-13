package datasources

import (
	"sync"
	"testing"
)

func resetListeners(t *testing.T) {
	t.Helper()
	configMu.Lock()
	configListeners = map[int]func(){}
	configNextID = 0
	configMu.Unlock()
}

func listenerCount() int {
	configMu.Lock()
	defer configMu.Unlock()
	return len(configListeners)
}

// Registrations used to be append-only, so a listener outlived whatever
// registered it: a process building more than one manager kept calling back
// into the ones that had already gone.
func TestOnConfigChange_UnsubscribeRemovesTheListener(t *testing.T) {
	resetListeners(t)

	calls := 0
	stop := OnConfigChange(func() { calls++ })

	NotifyConfigChanged()
	if calls != 1 {
		t.Fatalf("a registered listener must be called, got %d calls", calls)
	}

	stop()
	NotifyConfigChanged()
	if calls != 1 {
		t.Fatalf("an unsubscribed listener must not be called again, got %d calls", calls)
	}
	if listenerCount() != 0 {
		t.Fatalf("unsubscribing must drop the registration, %d left", listenerCount())
	}
}

func TestOnConfigChange_UnsubscribeIsIdempotent(t *testing.T) {
	resetListeners(t)

	stopA := OnConfigChange(func() {})
	OnConfigChange(func() {})

	stopA()
	stopA()

	if listenerCount() != 1 {
		t.Fatalf("a repeated unsubscribe must not remove someone else, %d left", listenerCount())
	}
}

func TestOnConfigChange_NilListenerIsSafeToUnsubscribe(t *testing.T) {
	resetListeners(t)

	stop := OnConfigChange(nil)
	stop()

	if listenerCount() != 0 {
		t.Fatalf("a nil listener must not be registered, %d present", listenerCount())
	}
}

// A listener is free to unsubscribe itself; notifying under the lock would
// deadlock on that.
func TestNotifyConfigChanged_ListenerCanUnsubscribeItself(t *testing.T) {
	resetListeners(t)

	var stop func()
	var once sync.Once
	done := make(chan struct{})

	stop = OnConfigChange(func() {
		once.Do(func() {
			stop()
			close(done)
		})
	})

	NotifyConfigChanged()

	select {
	case <-done:
	default:
		t.Fatal("the listener never ran")
	}
	if listenerCount() != 0 {
		t.Fatalf("the self-unsubscribe must have taken effect, %d left", listenerCount())
	}
}
