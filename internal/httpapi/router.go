package httpapi

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/rafaelmgr12/storgo/internal/node"
)

// NewHandler exposes a node. In open mode it needs a trusted network, because
// it authenticates nobody. In paired mode every route needs the API token.
// Middleware runs in registration order before dispatch.
func NewHandler(n *node.Node, middleware ...func(http.Handler) http.Handler) http.Handler {
	return newRouter(n, nil, middleware...)
}

// NewObservedHandler adds request logs and a /metrics route to NewHandler.
// The same middleware protects every endpoint, including /metrics.
func NewObservedHandler(n *node.Node, logger *slog.Logger, middleware ...func(http.Handler) http.Handler) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	m := &metrics{logger: logger, requests: make(map[metricKey]uint64)}
	return newRouter(n, m, middleware...)
}

func newRouter(n *node.Node, m *metrics, middleware ...func(http.Handler) http.Handler) *chi.Mux {
	h := &handler{node: n}
	r := chi.NewRouter()
	if m != nil {
		r.Use(m.observe)
	}
	r.Use(middleware...)
	if n.Paired() {
		r.Use(RequireToken(n.TokenFile()))
	}
	r.Use(routeRequest)
	r.NotFound(notFound)

	// Register the fallback first. A wrong method on a fixed path retains
	// its metric label and returns a JSON 404.
	fixed := func(method, path string, handle http.HandlerFunc) {
		r.HandleFunc(path, notFound)
		r.MethodFunc(method, path, handle)
	}
	fixed(http.MethodGet, "/health", h.health)
	fixed(http.MethodGet, "/ready", h.ready)
	fixed(http.MethodPost, "/objects", h.put)
	fixed(http.MethodGet, "/sync/status", h.syncStatus)
	if m != nil {
		fixed(http.MethodGet, "/metrics", func(w http.ResponseWriter, _ *http.Request) {
			m.write(w)
			writeReplicationMetrics(w, n.ReplicationStats())
		})
	}

	// The wildcard passes the full suffix to ID validation, including
	// empty and nested paths. A role that is off takes priority over 405.
	r.HandleFunc("/catalog/*", h.selection)
	r.HandleFunc("/sync/source/*", h.syncAccept)
	r.HandleFunc("/objects/*", withID(http.MethodGet, h.get))
	if n.Paired() {
		h.pairingRoutes(r, fixed)
		return r
	}
	// These connect to any address, without authentication.
	r.HandleFunc("/replicate/*", withID(http.MethodPost, transfer(n.Replicate)))
	r.HandleFunc("/fetch/*", withID(http.MethodPost, transfer(n.Fetch)))
	r.HandleFunc("/reconcile/*", withID(http.MethodPost, h.reconcile))
	return r
}

func notFound(w http.ResponseWriter, _ *http.Request) {
	failure(w, http.StatusNotFound, "not found")
}

type idHandler func(http.ResponseWriter, *http.Request, string)

func withID(method string, next idHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method {
			methodNotAllowed(w, method)
			return
		}
		next(w, r, r.PathValue("*"))
	}
}

// Match the decoded path as before. Route extension verbs through the same
// fallback as OPTIONS without changing the method seen by handlers.
func routeRequest(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := chi.RouteContext(r.Context())
		ctx.RoutePath = r.URL.Path
		switch r.Method {
		case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete:
			// These are the only verbs the API accepts.
		default:
			ctx.RouteMethod = http.MethodOptions
		}
		next.ServeHTTP(w, r)
	})
}

func routeLabel(r *http.Request) string {
	pattern := chi.RouteContext(r.Context()).RoutePattern()
	if pattern == "" {
		return "other"
	}
	return strings.Replace(pattern, "/*", "/{id}", 1)
}
