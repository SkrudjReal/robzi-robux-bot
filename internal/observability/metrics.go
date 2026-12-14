package observability

import (
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Metrics registers Prometheus counters and histograms for the bot runtime.
type Metrics struct {
	Registry        *prometheus.Registry
	UpdatesTotal    *prometheus.CounterVec
	ThrottledTotal  *prometheus.CounterVec
	ErrorsTotal     *prometheus.CounterVec
	HandlerDuration *prometheus.HistogramVec
	ActiveChats     prometheus.Gauge
}

func NewMetrics(namespace string) *Metrics {
	reg := prometheus.NewRegistry()
	m := &Metrics{
		Registry: reg,
		UpdatesTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "updates_total",
			Help:      "Total MTProto updates received by kind.",
		}, []string{"kind"}),
		ThrottledTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "throttled_total",
			Help:      "Total events dropped or rate-limited by throttling middleware.",
		}, []string{"kind"}),
		ErrorsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "errors_total",
			Help:      "Total handler or RPC errors by stage.",
		}, []string{"stage"}),
		HandlerDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: namespace,
			Name:      "handler_duration_seconds",
			Help:      "Handler latency distribution in seconds.",
			Buckets:   prometheus.DefBuckets,
		}, []string{"kind"}),
		ActiveChats: prometheus.NewGauge(prometheus.GaugeOpts{
			Namespace: namespace,
			Name:      "active_chats",
			Help:      "Number of active groups/channels tracked in the database.",
		}),
	}
	reg.MustRegister(m.UpdatesTotal, m.ThrottledTotal, m.ErrorsTotal, m.HandlerDuration, m.ActiveChats)
	return m
}

func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.Registry, promhttp.HandlerOpts{})
}
