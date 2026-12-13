package observability

import (
	"sync"
	"sync/atomic"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
)

func poolDesc(name, typ, help string) *prometheus.Desc {
	document(name, typ, help, nil)
	return prometheus.NewDesc(name, help, nil, nil)
}

var (
	poolAcquired = poolDesc("telescope_db_pool_acquired_connections", "gauge",
		"Postgres connections in use.")
	poolIdle = poolDesc("telescope_db_pool_idle_connections", "gauge",
		"Postgres connections open and free.")
	poolTotal = poolDesc("telescope_db_pool_connections", "gauge",
		"Postgres connections open, in use or free.")
	poolMax = poolDesc("telescope_db_pool_max_connections", "gauge",
		"The most Postgres connections the pool opens.")
	poolAcquires = poolDesc("telescope_db_pool_acquires_total", "counter",
		"Connections taken from the pool.")
	poolWaits = poolDesc("telescope_db_pool_waited_acquires_total", "counter",
		"Connections taken from the pool after waiting for one to free up or open.")
	poolCanceled = poolDesc("telescope_db_pool_canceled_acquires_total", "counter",
		"Waits for a connection given up because the request was canceled.")
	poolAcquireSeconds = poolDesc("telescope_db_pool_acquire_seconds_total", "counter",
		"Time spent taking connections from the pool, waits included.")
)

type poolCollector struct {
	pool atomic.Pointer[pgxpool.Pool]
}

var (
	exported     poolCollector
	registerPool sync.Once
)

func ExportPoolMetrics(pool *pgxpool.Pool) {
	exported.pool.Store(pool)
	registerPool.Do(func() { prometheus.MustRegister(&exported) })
}

func (c *poolCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{poolAcquired, poolIdle, poolTotal, poolMax, poolAcquires, poolWaits, poolCanceled, poolAcquireSeconds} {
		ch <- d
	}
}

func (c *poolCollector) Collect(ch chan<- prometheus.Metric) {
	pool := c.pool.Load()
	if pool == nil {
		return
	}
	st := pool.Stat()
	gauge := func(d *prometheus.Desc, v float64) { ch <- prometheus.MustNewConstMetric(d, prometheus.GaugeValue, v) }
	counter := func(d *prometheus.Desc, v float64) {
		ch <- prometheus.MustNewConstMetric(d, prometheus.CounterValue, v)
	}
	gauge(poolAcquired, float64(st.AcquiredConns()))
	gauge(poolIdle, float64(st.IdleConns()))
	gauge(poolTotal, float64(st.TotalConns()))
	gauge(poolMax, float64(st.MaxConns()))
	counter(poolAcquires, float64(st.AcquireCount()))
	counter(poolWaits, float64(st.EmptyAcquireCount()))
	counter(poolCanceled, float64(st.CanceledAcquireCount()))
	counter(poolAcquireSeconds, st.AcquireDuration().Seconds())
}
