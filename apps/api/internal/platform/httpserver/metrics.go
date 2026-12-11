package httpserver

import (
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// PoolStats is the pool snapshot exposed on /metrics. Values mirror the
// pgxpool.Stat accessors without coupling this package to pgx types.
type PoolStats struct {
	MaxConns      int32
	TotalConns    int32
	AcquiredConns int32
	IdleConns     int32
}

var durationBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

type requestKey struct {
	method string
	route  string
	status string
}

type durationKey struct {
	method string
	route  string
}

type durationHistogram struct {
	buckets []uint64
	sum     float64
	count   uint64
}

// Metrics is a dependency-free Prometheus-text metrics registry for HTTP RED
// signals and optional DB pool gauges. Cardinality is bounded by classifying
// routes (routeClass) instead of using raw paths.
type Metrics struct {
	mu        sync.Mutex
	requests  map[requestKey]uint64
	durations map[durationKey]*durationHistogram
	poolStats func() PoolStats
}

// NewMetrics constructs an empty metrics registry.
func NewMetrics() *Metrics {
	return &Metrics{
		requests:  make(map[requestKey]uint64),
		durations: make(map[durationKey]*durationHistogram),
	}
}

// SetPoolStatsFunc registers the DB pool snapshot source for pool gauges.
func (metrics *Metrics) SetPoolStatsFunc(fn func() PoolStats) {
	metrics.mu.Lock()
	defer metrics.mu.Unlock()
	metrics.poolStats = fn
}

func (metrics *Metrics) observe(method, route string, status int, seconds float64) {
	metrics.mu.Lock()
	defer metrics.mu.Unlock()

	key := requestKey{method: method, route: route, status: statusClass(status)}
	metrics.requests[key]++

	dkey := durationKey{method: method, route: route}
	histogram := metrics.durations[dkey]
	if histogram == nil {
		histogram = &durationHistogram{buckets: make([]uint64, len(durationBuckets))}
		metrics.durations[dkey] = histogram
	}
	for i, bound := range durationBuckets {
		if seconds <= bound {
			histogram.buckets[i]++
		}
	}
	histogram.sum += seconds
	histogram.count++
}

func statusClass(status int) string {
	switch {
	case status >= 200 && status < 300:
		return "2xx"
	case status >= 300 && status < 400:
		return "3xx"
	case status >= 400 && status < 500:
		return "4xx"
	case status >= 500 && status < 600:
		return "5xx"
	default:
		return "other"
	}
}

// routeClass maps a raw path to a bounded-cardinality route label.
func routeClass(path string) string {
	switch path {
	case "/livez", "/readyz", "/metrics", "/monitors", "/internal/checks/claim":
		return path
	}
	const monitorsPrefix = "/monitors/"
	const internalPrefix = "/internal/checks/"
	switch {
	case strings.HasPrefix(path, monitorsPrefix):
		rest := strings.TrimPrefix(path, monitorsPrefix)
		parts := strings.Split(rest, "/")
		switch {
		case len(parts) == 1 && parts[0] != "":
			return "/monitors/{id}"
		case len(parts) == 2 && parts[0] != "":
			switch parts[1] {
			case "latest-result", "availability", "scheduling", "history", "incidents":
				return "/monitors/{id}/" + parts[1]
			}
		}
	case strings.HasPrefix(path, internalPrefix):
		rest := strings.TrimPrefix(path, internalPrefix)
		parts := strings.Split(rest, "/")
		if len(parts) == 2 && parts[0] != "" && parts[1] == "result" {
			return "/internal/checks/{id}/result"
		}
	}
	return "other"
}

// Render writes the registry in Prometheus text exposition format.
func (metrics *Metrics) Render(writer io.Writer) {
	metrics.mu.Lock()
	defer metrics.mu.Unlock()

	requestKeys := make([]requestKey, 0, len(metrics.requests))
	for key := range metrics.requests {
		requestKeys = append(requestKeys, key)
	}
	sort.Slice(requestKeys, func(i, j int) bool {
		if requestKeys[i].route != requestKeys[j].route {
			return requestKeys[i].route < requestKeys[j].route
		}
		if requestKeys[i].method != requestKeys[j].method {
			return requestKeys[i].method < requestKeys[j].method
		}
		return requestKeys[i].status < requestKeys[j].status
	})

	durationKeys := make([]durationKey, 0, len(metrics.durations))
	for key := range metrics.durations {
		durationKeys = append(durationKeys, key)
	}
	sort.Slice(durationKeys, func(i, j int) bool {
		if durationKeys[i].route != durationKeys[j].route {
			return durationKeys[i].route < durationKeys[j].route
		}
		return durationKeys[i].method < durationKeys[j].method
	})

	_, _ = writer.Write([]byte("# HELP uptime_lab_http_requests_total Total HTTP requests by method, route class, and status class.\n"))
	_, _ = writer.Write([]byte("# TYPE uptime_lab_http_requests_total counter\n"))
	for _, key := range requestKeys {
		_, _ = fmt.Fprintf(writer, "uptime_lab_http_requests_total{method=%s,route=%s,status=%s} %d\n",
			strconv.Quote(key.method), strconv.Quote(key.route), strconv.Quote(key.status), metrics.requests[key])
	}

	_, _ = writer.Write([]byte("# HELP uptime_lab_http_request_duration_seconds HTTP request duration in seconds by method and route class.\n"))
	_, _ = writer.Write([]byte("# TYPE uptime_lab_http_request_duration_seconds histogram\n"))
	for _, key := range durationKeys {
		histogram := metrics.durations[key]
		labels := fmt.Sprintf("method=%s,route=%s", strconv.Quote(key.method), strconv.Quote(key.route))
		for i, bound := range durationBuckets {
			_, _ = fmt.Fprintf(writer, "uptime_lab_http_request_duration_seconds_bucket{%s,le=%s} %d\n",
				labels, strconv.Quote(strconv.FormatFloat(bound, 'g', -1, 64)), histogram.buckets[i])
		}
		_, _ = fmt.Fprintf(writer, "uptime_lab_http_request_duration_seconds_bucket{%s,le=\"+Inf\"} %d\n", labels, histogram.count)
		_, _ = fmt.Fprintf(writer, "uptime_lab_http_request_duration_seconds_sum{%s} %s\n", labels, strconv.FormatFloat(histogram.sum, 'g', -1, 64))
		_, _ = fmt.Fprintf(writer, "uptime_lab_http_request_duration_seconds_count{%s} %d\n", labels, histogram.count)
	}

	if metrics.poolStats != nil {
		stats := metrics.poolStats()
		_, _ = writer.Write([]byte("# HELP uptime_lab_db_pool_max_conns Maximum DB pool connections.\n"))
		_, _ = writer.Write([]byte("# TYPE uptime_lab_db_pool_max_conns gauge\n"))
		_, _ = fmt.Fprintf(writer, "uptime_lab_db_pool_max_conns %d\n", stats.MaxConns)
		_, _ = writer.Write([]byte("# HELP uptime_lab_db_pool_total_conns Total DB pool connections.\n"))
		_, _ = writer.Write([]byte("# TYPE uptime_lab_db_pool_total_conns gauge\n"))
		_, _ = fmt.Fprintf(writer, "uptime_lab_db_pool_total_conns %d\n", stats.TotalConns)
		_, _ = writer.Write([]byte("# HELP uptime_lab_db_pool_acquired_conns Acquired DB pool connections.\n"))
		_, _ = writer.Write([]byte("# TYPE uptime_lab_db_pool_acquired_conns gauge\n"))
		_, _ = fmt.Fprintf(writer, "uptime_lab_db_pool_acquired_conns %d\n", stats.AcquiredConns)
		_, _ = writer.Write([]byte("# HELP uptime_lab_db_pool_idle_conns Idle DB pool connections.\n"))
		_, _ = writer.Write([]byte("# TYPE uptime_lab_db_pool_idle_conns gauge\n"))
		_, _ = fmt.Fprintf(writer, "uptime_lab_db_pool_idle_conns %d\n", stats.IdleConns)
	}
}
