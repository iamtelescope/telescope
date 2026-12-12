package observability

import (
	"slices"
	"strings"
	"sync"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

type MetricDoc struct {
	Name   string
	Type   string
	Help   string
	Labels []string
}

var (
	catalogMu sync.Mutex
	catalog   []MetricDoc
)

func document(name, typ, help string, labels []string) {
	catalogMu.Lock()
	defer catalogMu.Unlock()
	catalog = append(catalog, MetricDoc{Name: name, Type: typ, Help: help, Labels: slices.Clone(labels)})
}

func Documented() []MetricDoc {
	catalogMu.Lock()
	defer catalogMu.Unlock()
	out := slices.Clone(catalog)
	slices.SortFunc(out, func(a, b MetricDoc) int { return strings.Compare(a.Name, b.Name) })
	return out
}

func CounterVec(opts prometheus.CounterOpts, labels ...string) *prometheus.CounterVec {
	document(opts.Name, "counter", opts.Help, labels)
	return promauto.NewCounterVec(opts, labels)
}

func GaugeVec(opts prometheus.GaugeOpts, labels ...string) *prometheus.GaugeVec {
	document(opts.Name, "gauge", opts.Help, labels)
	return promauto.NewGaugeVec(opts, labels)
}

func HistogramVec(opts prometheus.HistogramOpts, labels ...string) *prometheus.HistogramVec {
	document(opts.Name, "histogram", opts.Help, labels)
	return promauto.NewHistogramVec(opts, labels)
}
