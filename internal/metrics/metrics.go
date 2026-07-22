// Package metrics fournit une télémétrie Prometheus-compatible sans dépendance
// externe. Les compteurs sont volontairement petits et stables : ils doivent
// pouvoir tourner sur le control plane d'une PME comme dans les tests.
package metrics

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Jaikin-SASU/murmuration/pkg/backend"
)

// Registry agrège les métriques du gateway.
type Registry struct {
	requestsTotal    atomic.Int64
	requestsSuccess  atomic.Int64
	requestsFailed   atomic.Int64
	retriesTotal     atomic.Int64
	inflight         atomic.Int64
	promptTokens     atomic.Int64
	completionTokens atomic.Int64

	mu     sync.Mutex
	models map[string]*modelStats
	nodes  map[string]*modelStats
}

type modelStats struct {
	requests atomic.Int64
	failed   atomic.Int64
	retries  atomic.Int64
	seconds  atomic.Int64 // durée en nanosecondes
}

// New crée un registre vide.
func New() *Registry {
	return &Registry{
		models: make(map[string]*modelStats),
		nodes:  make(map[string]*modelStats),
	}
}

// Start marque une requête en vol et renvoie sa fonction de clôture.
func (r *Registry) Start() func() {
	r.requestsTotal.Add(1)
	r.inflight.Add(1)
	return func() { r.inflight.Add(-1) }
}

// Record publie le résultat final d'une requête. retries est le nombre de
// changements de node, pas le nombre total de tentatives.
func (r *Registry) Record(model, node string, duration time.Duration, success bool, retries int, usage backend.Usage) {
	if success {
		r.requestsSuccess.Add(1)
	} else {
		r.requestsFailed.Add(1)
	}
	if retries > 0 {
		r.retriesTotal.Add(int64(retries))
	}
	r.promptTokens.Add(int64(usage.PromptTokens))
	r.completionTokens.Add(int64(usage.CompletionTokens))

	r.recordSeries(r.models, model, duration, success, retries)
	if node != "" {
		r.recordSeries(r.nodes, node, duration, success, retries)
	}
}

func (r *Registry) recordSeries(series map[string]*modelStats, key string, duration time.Duration, success bool, retries int) {
	r.mu.Lock()
	stats := series[key]
	if stats == nil {
		stats = &modelStats{}
		series[key] = stats
	}
	r.mu.Unlock()
	stats.requests.Add(1)
	if !success {
		stats.failed.Add(1)
	}
	stats.retries.Add(int64(retries))
	stats.seconds.Add(duration.Nanoseconds())
}

// InFlight renvoie le nombre de requêtes actuellement en cours.
func (r *Registry) InFlight() int64 { return r.inflight.Load() }

// Handler expose les métriques en format texte Prometheus.
func (r *Registry) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(r.exposition()))
	})
}

func (r *Registry) exposition() string {
	var b strings.Builder
	writeGauge := func(name string, value int64) {
		fmt.Fprintf(&b, "# TYPE %s gauge\n%s %d\n", name, name, value)
	}
	writeCounter := func(name string, value int64) {
		fmt.Fprintf(&b, "# TYPE %s counter\n%s_total %d\n", name, name, value)
	}
	writeCounter("murmuration_requests", r.requestsTotal.Load())
	writeCounter("murmuration_requests_success", r.requestsSuccess.Load())
	writeCounter("murmuration_requests_failed", r.requestsFailed.Load())
	writeCounter("murmuration_retries", r.retriesTotal.Load())
	writeCounter("murmuration_prompt_tokens", r.promptTokens.Load())
	writeCounter("murmuration_completion_tokens", r.completionTokens.Load())
	writeGauge("murmuration_inflight_requests", r.inflight.Load())

	r.mu.Lock()
	models := make([]string, 0, len(r.models))
	for model := range r.models {
		models = append(models, model)
	}
	sort.Strings(models)
	stats := make(map[string]*modelStats, len(models))
	for _, model := range models {
		stats[model] = r.models[model]
	}
	r.mu.Unlock()
	fmt.Fprintln(&b, "# TYPE murmuration_model_requests counter")
	fmt.Fprintln(&b, "# TYPE murmuration_model_failures counter")
	fmt.Fprintln(&b, "# TYPE murmuration_model_retries counter")
	fmt.Fprintln(&b, "# TYPE murmuration_model_duration_seconds counter")
	for _, model := range models {
		label := escapeLabel(model)
		s := stats[model]
		fmt.Fprintf(&b, "murmuration_model_requests{model=\"%s\"} %d\n", label, s.requests.Load())
		fmt.Fprintf(&b, "murmuration_model_failures{model=\"%s\"} %d\n", label, s.failed.Load())
		fmt.Fprintf(&b, "murmuration_model_retries{model=\"%s\"} %d\n", label, s.retries.Load())
		fmt.Fprintf(&b, "murmuration_model_duration_seconds{model=\"%s\"} %.9f\n", label, float64(s.seconds.Load())/float64(time.Second))
	}

	r.mu.Lock()
	nodes := make([]string, 0, len(r.nodes))
	for node := range r.nodes {
		nodes = append(nodes, node)
	}
	sort.Strings(nodes)
	nodeStats := make(map[string]*modelStats, len(nodes))
	for _, node := range nodes {
		nodeStats[node] = r.nodes[node]
	}
	r.mu.Unlock()
	fmt.Fprintln(&b, "# TYPE murmuration_node_requests counter")
	fmt.Fprintln(&b, "# TYPE murmuration_node_failures counter")
	fmt.Fprintln(&b, "# TYPE murmuration_node_duration_seconds counter")
	for _, node := range nodes {
		label := escapeLabel(node)
		s := nodeStats[node]
		fmt.Fprintf(&b, "murmuration_node_requests{node=\"%s\"} %d\n", label, s.requests.Load())
		fmt.Fprintf(&b, "murmuration_node_failures{node=\"%s\"} %d\n", label, s.failed.Load())
		fmt.Fprintf(&b, "murmuration_node_duration_seconds{node=\"%s\"} %.9f\n", label, float64(s.seconds.Load())/float64(time.Second))
	}
	return b.String()
}

func escapeLabel(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, `"`, `\"`)
	return strings.ReplaceAll(v, "\n", `\n`)
}
