// Package server câble le control plane : registry (état du parc), scheduler
// (décision), gateway (API publique) et les endpoints internes par lesquels les
// agents publient leur télémétrie.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/Jaikin-SASU/murmuration/internal/gateway"
	"github.com/Jaikin-SASU/murmuration/pkg/backend"
	"github.com/Jaikin-SASU/murmuration/pkg/capability"
	"github.com/Jaikin-SASU/murmuration/pkg/registry"
	"github.com/Jaikin-SASU/murmuration/pkg/scheduler"
)

// BackendFactory construit le Backend joignable pour un node donné. Injectable
// pour les tests.
type BackendFactory func(n capability.Node, backendName string) (backend.Backend, error)

var errUnsupportedBackend = cfgError{"backend non supporté par cette factory"}

// DefaultBackendFactory construit le backend implémenté localement à partir de
// l'endpoint publié par le node.
func DefaultBackendFactory(n capability.Node, backendName string) (backend.Backend, error) {
	if backendName != "ollama" {
		return nil, errUnsupportedBackend
	}
	url := n.Caps.Endpoints[backendName]
	if url == "" {
		return nil, errNoEndpoint
	}
	return backend.NewOllama(url), nil
}

type cfgError struct{ msg string }

func (e cfgError) Error() string { return e.msg }

var errNoEndpoint = cfgError{"le node ne publie pas d'endpoint pour ce backend"}

// Server est le control plane.
type Server struct {
	reg     *registry.Registry
	sched   *scheduler.Scheduler
	factory BackendFactory
	auth    Authenticator
	gw      *gateway.Gateway

	failureMu       sync.Mutex
	failureCooldown time.Duration
	failures        map[routeKey]time.Time
	now             func() time.Time

	routeMu  sync.Mutex
	inflight map[string]int
}

type routeKey struct {
	nodeID string
	model  string
}

// Options configure le serveur.
type Options struct {
	Registry        *registry.Registry
	Scheduler       *scheduler.Scheduler
	Factory         BackendFactory
	Auth            Authenticator
	FailureCooldown time.Duration
	Now             func() time.Time
}

// New crée le serveur. Les champs nil reçoivent des valeurs par défaut.
func New(opts Options) *Server {
	s := &Server{
		reg:             opts.Registry,
		sched:           opts.Scheduler,
		factory:         opts.Factory,
		auth:            opts.Auth,
		failureCooldown: opts.FailureCooldown,
		failures:        make(map[routeKey]time.Time),
		now:             opts.Now,
		inflight:        make(map[string]int),
	}
	if s.reg == nil {
		s.reg = registry.New(defaultTTL)
	}
	if s.sched == nil {
		s.sched = scheduler.New(scheduler.DefaultPolicy())
	}
	if s.factory == nil {
		s.factory = DefaultBackendFactory
	}
	if s.auth == nil {
		s.auth = AllowAll{}
	}
	if s.failureCooldown <= 0 {
		s.failureCooldown = defaultFailureCooldown
	}
	if s.now == nil {
		s.now = time.Now
	}
	s.gw = gateway.New(s)
	return s
}

// Route implémente gateway.Router : choisit un node via le scheduler et
// construit son backend.
func (s *Server) Route(ctx context.Context, model string, excludedNodeIDs ...string) (backend.Backend, string, error) {
	// Le choix et la réservation forment une seule section critique : deux
	// requêtes concurrentes voient ainsi la charge créée l'une par l'autre.
	s.routeMu.Lock()
	defer s.routeMu.Unlock()
	nodes := s.routeCandidatesWithLoad(s.reg.List(), model, excludedNodeIDs)
	if be, nodeID, ok, err := s.routeWithBackendPreference(nodes, model, false); ok || err != nil {
		if ok {
			s.inflight[nodeID]++
		}
		return be, nodeID, err
	}
	if be, nodeID, ok, err := s.routeWithBackendPreference(nodes, model, true); ok || err != nil {
		if ok {
			s.inflight[nodeID]++
		}
		return be, nodeID, err
	}
	return nil, "", scheduler.ErrNoCapacity
}

func (s *Server) routeCandidatesWithLoad(nodes []capability.Node, model string, excludedNodeIDs []string) []capability.Node {
	nodes = s.routeCandidates(nodes, model, excludedNodeIDs)
	for i := range nodes {
		nodes[i].InflightRequests += s.inflight[nodes[i].ID]
	}
	return nodes
}

func (s *Server) routeCandidates(nodes []capability.Node, model string, excludedNodeIDs []string) []capability.Node {
	excluded := make(map[string]struct{}, len(excludedNodeIDs))
	for _, id := range excludedNodeIDs {
		excluded[id] = struct{}{}
	}
	now := s.now()
	out := make([]capability.Node, 0, len(nodes))
	for _, node := range nodes {
		if _, skip := excluded[node.ID]; skip {
			continue
		}
		if s.inCooldown(routeKey{nodeID: node.ID, model: model}, now) {
			continue
		}
		out = append(out, node)
	}
	return out
}

func (s *Server) inCooldown(key routeKey, now time.Time) bool {
	s.failureMu.Lock()
	defer s.failureMu.Unlock()
	until, ok := s.failures[key]
	if !ok {
		return false
	}
	if !now.Before(until) {
		delete(s.failures, key)
		return false
	}
	return true
}

// ObserveRouteResult implémente gateway.RouteObserver. Le cooldown est propre
// au modèle : un modèle absent ne condamne pas les autres modèles du node.
func (s *Server) ObserveRouteResult(nodeID, model string, err error) {
	s.ReleaseRoute(nodeID)
	if nodeID == "" || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return
	}
	key := routeKey{nodeID: nodeID, model: model}
	s.failureMu.Lock()
	defer s.failureMu.Unlock()
	if err == nil {
		delete(s.failures, key)
		return
	}
	s.failures[key] = s.now().Add(s.failureCooldown)
}

// ReleaseRoute libère une réservation sans qualifier le backend d'heureux ou
// fautif (par exemple si la réponse HTTP ne sait pas streamer).
func (s *Server) ReleaseRoute(nodeID string) {
	if nodeID == "" {
		return
	}
	s.routeMu.Lock()
	defer s.routeMu.Unlock()
	if s.inflight[nodeID] <= 1 {
		delete(s.inflight, nodeID)
		return
	}
	s.inflight[nodeID]--
}

func (s *Server) nodesWithRouteLoad() []capability.Node {
	s.routeMu.Lock()
	defer s.routeMu.Unlock()
	nodes := s.reg.List()
	for i := range nodes {
		nodes[i].InflightRequests += s.inflight[nodes[i].ID]
	}
	return nodes
}

var backendPreference = []string{"ollama", "bitnet-cpp", "llama-rpc"}

func (s *Server) routeWithBackendPreference(nodes []capability.Node, model string, allowNeedsLoad bool) (backend.Backend, string, bool, error) {
	for _, backendName := range backendPreference {
		d, err := s.sched.Pick(nodes, scheduler.Request{Model: model, Backend: backendName})
		if err != nil {
			continue
		}
		if d.NeedsLoad && !allowNeedsLoad {
			continue
		}
		be, err := s.factory(d.Node, backendName)
		if err == nil {
			return be, d.Node.ID, true, nil
		}
		if !errors.Is(err, errUnsupportedBackend) && !errors.Is(err, errNoEndpoint) {
			return nil, "", false, err
		}
	}
	return nil, "", false, nil
}

// Models implémente gateway.Router : union des modèles chargés sur le parc.
func (s *Server) Models(ctx context.Context) []string {
	set := make(map[string]struct{})
	for _, n := range s.reg.List() {
		for _, m := range n.Caps.LoadedModels {
			set[m] = struct{}{}
		}
	}
	out := make([]string, 0, len(set))
	for m := range set {
		out = append(out, m)
	}
	sort.Strings(out)
	return out
}

// Handler renvoie le routeur HTTP complet (public + interne).
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Plan public (API OpenAI), protégé par l'authentificateur.
	mux.Handle("/v1/", s.withAuth(s.gw.Handler()))
	mux.Handle("/metrics", s.withAuth(s.gw.Metrics().Handler()))
	mux.Handle("/healthz", s.gw.Handler())
	mux.HandleFunc("GET /dashboard", serveDashboard)

	// Plan de contrôle : les agents publient leur télémétrie. La même interface
	// d'auth protège les deux plans ; une future identité AD pourra les distinguer.
	mux.Handle("POST /internal/v1/heartbeat", s.withAuth(http.HandlerFunc(s.handleHeartbeat)))
	mux.Handle("GET /internal/v1/nodes", s.withAuth(http.HandlerFunc(s.handleListNodes)))

	return mux
}

func (s *Server) withAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := s.auth.Authenticate(r); err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": map[string]string{"type": "unauthorized", "message": err.Error()},
			})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleHeartbeat(w http.ResponseWriter, r *http.Request) {
	var node capability.Node
	if err := json.NewDecoder(r.Body).Decode(&node); err != nil {
		http.Error(w, "JSON invalide", http.StatusBadRequest)
		return
	}
	if node.ID == "" {
		http.Error(w, "champ 'id' requis", http.StatusBadRequest)
		return
	}
	s.reg.Upsert(node)
	// v1 : pas de directive serveur→agent (ADR-0008, l'agent poll au heartbeat).
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
}

func (s *Server) handleListNodes(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(s.nodesWithRouteLoad())
}
