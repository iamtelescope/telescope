package datasources

import "sync"

// Connection and source edits tell the Kubernetes collector to reconcile
// early instead of waiting out its interval.
//
// Registrations used to be append-only, so a listener outlived whatever
// registered it: every manager ever built stayed subscribed for the life of
// the process, and a configuration change called back into all of them. One
// long-lived manager made that invisible, and a process that builds more than
// one -- a test binary constructing runtimes -- accumulated callbacks into
// runtimes that had already gone.
var (
	configMu        sync.Mutex
	configListeners = map[int]func(){}
	configNextID    int
)

// OnConfigChange returns the function that undoes the registration. Callers
// that outlive the process need not use it; anything with a lifecycle should
// call it when that lifecycle ends.
func OnConfigChange(fn func()) func() {
	if fn == nil {
		return func() {}
	}
	configMu.Lock()
	id := configNextID
	configNextID++
	configListeners[id] = fn
	configMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			configMu.Lock()
			delete(configListeners, id)
			configMu.Unlock()
		})
	}
}

func NotifyConfigChanged() {
	configMu.Lock()
	listeners := make([]func(), 0, len(configListeners))
	for _, fn := range configListeners {
		listeners = append(listeners, fn)
	}
	configMu.Unlock()

	// Called outside the lock: a listener is free to unsubscribe itself, and
	// doing that while the notification held the lock would deadlock.
	for _, fn := range listeners {
		fn()
	}
}
