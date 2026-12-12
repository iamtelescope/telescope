package datasources

import (
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/iamtelescope/telescope/internal/observability"
)

const (
	DefaultPoolMaxOpenConns = 100
	DefaultPoolMaxIdleConns = 2
	DefaultPoolIdleTimeout  = time.Minute

	maxSweepInterval = 15 * time.Second
	minSweepInterval = 5 * time.Millisecond
)

type PoolSettings struct {
	MaxOpenConns int
	MaxIdleConns int
	IdleTimeout  time.Duration
}

func (p PoolSettings) WithDefaults() PoolSettings {
	if p.MaxOpenConns <= 0 {
		p.MaxOpenConns = DefaultPoolMaxOpenConns
	}
	if p.MaxIdleConns <= 0 {
		p.MaxIdleConns = DefaultPoolMaxIdleConns
	}
	if p.MaxIdleConns > p.MaxOpenConns {
		p.MaxIdleConns = p.MaxOpenConns
	}
	if p.IdleTimeout <= 0 {
		p.IdleTimeout = DefaultPoolIdleTimeout
	}
	return p
}

type PoolPolicy struct {
	settings atomic.Pointer[PoolSettings]
}

func (p *PoolPolicy) Set(s PoolSettings) {
	s = s.WithDefaults()
	p.settings.Store(&s)
}

func (p *PoolPolicy) Get() PoolSettings {
	if s := p.settings.Load(); s != nil {
		return *s
	}
	return PoolSettings{}.WithDefaults()
}

func (p *PoolPolicy) IdleTimeout() time.Duration { return p.Get().IdleTimeout }

var (
	cachedClients = observability.GaugeVec(prometheus.GaugeOpts{
		Name: "telescope_datasource_clients",
		Help: "Clients of data sources the server keeps open, by kind. One client is one pool of connections for one Telescope connection.",
	}, "kind")
	cachedConnections = observability.GaugeVec(prometheus.GaugeOpts{
		Name: "telescope_datasource_connections",
		Help: "Connections to data sources open in the kept clients, by kind and state: in_use or idle. Updated every few seconds.",
	}, "kind", "state")
)

type ConnStats struct {
	InUse int
	Idle  int
}

type ClientCache[C io.Closer] struct {
	Kind  string
	Idle  func() time.Duration
	Stats func(C) ConnStats

	mu       sync.Mutex
	entries  map[string]*cachedClient[C]
	failures map[string]openFailure
	sweeping bool
}

type openFailure struct {
	message string
	at      time.Time
}

type cachedClient[C io.Closer] struct {
	once     sync.Once
	client   C
	err      error
	opened   bool
	refs     int
	lastUsed time.Time
}

func (c *ClientCache[C]) idleTime() time.Duration {
	if c.Idle != nil {
		if d := c.Idle(); d > 0 {
			return d
		}
	}
	return DefaultPoolIdleTimeout
}

func (c *ClientCache[C]) Acquire(key string, open func() (C, error)) (C, func(), error) {
	c.mu.Lock()
	if c.entries == nil {
		c.entries = map[string]*cachedClient[C]{}
	}
	e := c.entries[key]
	if e == nil {
		e = &cachedClient[C]{}
		c.entries[key] = e
	}
	e.refs++
	e.lastUsed = time.Now()
	if !c.sweeping {
		c.sweeping = true
		go c.sweepLoop()
	}
	c.mu.Unlock()

	e.once.Do(func() {
		e.client, e.err = open()
		c.mu.Lock()
		e.opened = e.err == nil
		if e.err != nil {
			if c.failures == nil {
				c.failures = map[string]openFailure{}
			}
			c.failures[key] = openFailure{message: HideAddress(e.err).Error(), at: time.Now()}
		}
		c.mu.Unlock()
	})
	if e.err != nil {
		c.mu.Lock()
		e.refs--
		if c.entries[key] == e {
			delete(c.entries, key)
		}
		c.mu.Unlock()
		var none C
		return none, nil, e.err
	}

	var released sync.Once
	release := func() {
		released.Do(func() {
			c.mu.Lock()
			e.refs--
			e.lastUsed = time.Now()
			c.mu.Unlock()
		})
	}
	return e.client, release, nil
}

func (c *ClientCache[C]) Status(key string) PoolStatus {
	c.mu.Lock()
	var out PoolStatus
	var client C
	if e := c.entries[key]; e != nil && e.opened {
		out.Open = true
		out.Queries = e.refs
		used := e.lastUsed
		out.LastUsedAt = &used
		client = e.client
	}
	if f, ok := c.failures[key]; ok {
		at := f.at
		out.LastError, out.LastErrorAt = f.message, &at
	}
	c.mu.Unlock()

	if out.Open && c.Stats != nil {
		st := c.Stats(client)
		out.InUse, out.Idle = st.InUse, st.Idle
	}
	return out
}

func (c *ClientCache[C]) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

func (c *ClientCache[C]) sweepLoop() {
	for {
		time.Sleep(min(max(c.idleTime()/4, minSweepInterval), maxSweepInterval))
		if c.sweep() {
			return
		}
	}
}

func (c *ClientCache[C]) sweep() bool {
	idle := c.idleTime()
	now := time.Now()

	c.mu.Lock()
	var stale, live []C
	for k, e := range c.entries {
		switch {
		case !e.opened:
		case e.refs == 0 && now.Sub(e.lastUsed) > idle:
			delete(c.entries, k)
			stale = append(stale, e.client)
		default:
			live = append(live, e.client)
		}
	}
	clients := len(c.entries)
	done := clients == 0
	if done {
		c.sweeping = false
	}
	c.mu.Unlock()

	for _, client := range stale {
		_ = client.Close()
	}
	if c.Kind != "" {
		var total ConnStats
		if c.Stats != nil {
			for _, client := range live {
				st := c.Stats(client)
				total.InUse += st.InUse
				total.Idle += st.Idle
			}
		}
		cachedClients.WithLabelValues(c.Kind).Set(float64(clients))
		cachedConnections.WithLabelValues(c.Kind, "in_use").Set(float64(total.InUse))
		cachedConnections.WithLabelValues(c.Kind, "idle").Set(float64(total.Idle))
	}
	return done
}
