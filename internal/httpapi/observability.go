package httpapi

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/rafaelmgr12/storgo/internal/node"
)

type metricKey struct{ method, route, status string }
type metrics struct {
	mu       sync.Mutex
	requests map[metricKey]uint64
}
type responseStatus struct {
	http.ResponseWriter
	status int
}

func (w *responseStatus) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}
func (w *responseStatus) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(p)
}

type replicationReporter interface {
	ReplicationStats() node.ReplicationStats
}

func (h *handler) ReplicationStats() node.ReplicationStats {
	return h.node.ReplicationStats()
}

// Observe logs HTTP requests and exports low-cardinality Prometheus counters at
// /metrics. Handlers that provide ReplicationStats also expose outbound pushes.
// Raw URLs, object IDs and peer addresses are not logged or labeled.
func Observe(next http.Handler, logger *slog.Logger) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	m := &metrics{requests: make(map[metricKey]uint64)}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		route, _ := matchRoute(r.URL.Path)
		method := r.Method
		if method != http.MethodGet && method != http.MethodPost {
			method = "OTHER"
		}
		wrapped := &responseStatus{ResponseWriter: w}
		if r.URL.Path == "/metrics" && r.Method == http.MethodGet {
			m.write(wrapped)
			if reporter, ok := next.(replicationReporter); ok {
				writeReplicationMetrics(wrapped, reporter.ReplicationStats())
			}
		} else {
			next.ServeHTTP(wrapped, r)
		}
		if wrapped.status == 0 {
			wrapped.status = http.StatusOK
		}
		status := fmt.Sprintf("%dxx", wrapped.status/100)
		m.mu.Lock()
		m.requests[metricKey{method, route, status}]++
		m.mu.Unlock()
		logger.Info("http request", "method", method, "route", route, "status", wrapped.status, "duration_ms", time.Since(start).Milliseconds())
	})
}

func (m *metrics) write(w http.ResponseWriter) {
	m.mu.Lock()
	items := make(map[metricKey]uint64, len(m.requests))
	for k, v := range m.requests {
		items[k] = v
	}
	m.mu.Unlock()
	keys := make([]metricKey, 0, len(items))
	for k := range items {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return fmt.Sprint(keys[i]) < fmt.Sprint(keys[j]) })
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	fmt.Fprintln(w, "# HELP storgo_http_requests_total Total HTTP requests by bounded route, method and response class.")
	fmt.Fprintln(w, "# TYPE storgo_http_requests_total counter")
	for _, k := range keys {
		fmt.Fprintf(w, "storgo_http_requests_total{method=%q,route=%q,status=%q} %d\n", k.method, k.route, k.status, items[k])
	}
}

func writeReplicationMetrics(w io.Writer, stats node.ReplicationStats) {
	fmt.Fprintln(w, "# HELP storgo_replication_attempts_total Completed outbound push attempts by outcome.")
	fmt.Fprintln(w, "# TYPE storgo_replication_attempts_total counter")
	fmt.Fprintf(w, "storgo_replication_attempts_total{outcome=%q} %d\n", "success", stats.Successes)
	fmt.Fprintf(w, "storgo_replication_attempts_total{outcome=%q} %d\n", "failure", stats.Failures)
}
