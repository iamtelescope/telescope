package background

import (
	"context"
	"fmt"
	"sort"
	"sync"

	"github.com/google/uuid"
)

type Worker interface {
	Name() string
	Run(ctx context.Context) error
}

type Registry struct {
	mu    sync.RWMutex
	build map[string]func() (Worker, error)
}

func NewRegistry() *Registry {
	return &Registry{build: map[string]func() (Worker, error){}}
}

func (r *Registry) Register(name string, build func() (Worker, error)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.build[name] = build
}

func (r *Registry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.build))
	for name := range r.build {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func (r *Registry) Build(name string) (Worker, error) {
	r.mu.RLock()
	build, ok := r.build[name]
	r.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("unknown worker %q; available: %v", name, r.Names())
	}
	return build()
}

var InstanceID = uuid.NewString()
