package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Jaikin-SASU/murmuration/pkg/backend"
	"github.com/Jaikin-SASU/murmuration/pkg/capability"
	"github.com/Jaikin-SASU/murmuration/pkg/registry"
	"github.com/Jaikin-SASU/murmuration/pkg/scheduler"
)

func newTestServer(auth Authenticator) *Server {
	return New(Options{
		Registry:  registry.New(10 * time.Second),
		Scheduler: scheduler.New(scheduler.DefaultPolicy()),
		Auth:      auth,
		// Le factory ignore le node et renvoie un backend déterministe.
		Factory: func(capability.Node, string) (backend.Backend, error) {
			return backend.NewFake([]string{"llama3"}, "ok"), nil
		},
	})
}

func registerNode(t *testing.T, srv *httptest.Server, n capability.Node) {
	t.Helper()
	b, _ := json.Marshal(n)
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/internal/v1/heartbeat", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("heartbeat statut = %d", resp.StatusCode)
	}
}

func freeNode(id string) capability.Node {
	return capability.Node{
		ID:       id,
		Presence: capability.PresenceFree,
		Caps: capability.Capabilities{
			GPUs:         []capability.GPUInfo{{Vendor: capability.VendorNVIDIA, VRAMTotalMB: 24000, VRAMFreeMB: 20000}},
			Backends:     []string{"ollama"},
			LoadedModels: []string{"llama3"},
			Endpoints:    map[string]string{"ollama": "http://127.0.0.1:11434"},
		},
	}
}

func TestHeartbeatThenRoute(t *testing.T) {
	s := newTestServer(AllowAll{})
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()

	registerNode(t, srv, freeNode("n1"))

	// Models doit refléter le modèle chargé.
	if got := s.Models(context.Background()); len(got) != 1 || got[0] != "llama3" {
		t.Fatalf("Models = %v", got)
	}

	// Une requête chat doit être routée et produire une réponse.
	body := `{"model":"llama3","messages":[{"role":"user","content":"hi"}]}`
	resp, err := http.Post(srv.URL+"/v1/chat/completions", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chat statut = %d", resp.StatusCode)
	}
}

func TestMetricsEndpoint(t *testing.T) {
	s := newTestServer(AllowAll{})
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	registerNode(t, srv, freeNode("metrics-node"))

	body := `{"model":"llama3","messages":[{"role":"user","content":"hi"}]}`
	resp, err := http.Post(srv.URL+"/v1/chat/completions", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	metricsResp, err := http.Get(srv.URL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer metricsResp.Body.Close()
	raw, _ := io.ReadAll(metricsResp.Body)
	if metricsResp.StatusCode != http.StatusOK || !strings.Contains(string(raw), "murmuration_requests_total 1") {
		t.Fatalf("métriques inattendues: statut=%d body=%s", metricsResp.StatusCode, raw)
	}
}

func TestDefaultBackendFactory(t *testing.T) {
	n := capability.Node{Caps: capability.Capabilities{Endpoints: map[string]string{"ollama": "http://x:11434"}}}
	if _, err := DefaultBackendFactory(n, "ollama"); err != nil {
		t.Fatalf("factory devrait réussir: %v", err)
	}
	if _, err := DefaultBackendFactory(n, "bitnet-cpp"); err == nil {
		t.Fatal("factory par défaut ne doit pas annoncer un backend non implémenté")
	}
	if _, err := DefaultBackendFactory(capability.Node{}, "ollama"); err == nil {
		t.Fatal("factory devrait échouer sans endpoint")
	}
}

func TestRouteCanUseInjectedNonOllamaBackend(t *testing.T) {
	called := ""
	s := New(Options{
		Registry:  registry.New(10 * time.Second),
		Scheduler: scheduler.New(scheduler.DefaultPolicy()),
		Factory: func(_ capability.Node, backendName string) (backend.Backend, error) {
			called = backendName
			if backendName != "bitnet-cpp" {
				return nil, errUnsupportedBackend
			}
			return backend.NewFake([]string{"bitnet-b1.58"}, "ok"), nil
		},
	})

	s.reg.Upsert(capability.Node{
		ID:       "cpu1",
		Presence: capability.PresenceFree,
		Caps: capability.Capabilities{
			Backends:     []string{"bitnet-cpp"},
			LoadedModels: []string{"bitnet-b1.58"},
			Endpoints:    map[string]string{"bitnet-cpp": "http://127.0.0.1:8081"},
		},
	})

	if _, nodeID, err := s.Route(context.Background(), "bitnet-b1.58"); err != nil {
		t.Fatalf("route devrait réussir via bitnet-cpp: %v", err)
	} else if nodeID != "cpu1" {
		t.Fatalf("node inattendu: %q", nodeID)
	}
	if called != "bitnet-cpp" {
		t.Fatalf("backend appelé = %q, attendu bitnet-cpp", called)
	}
}

func TestRoutePrefersLoadedModelAcrossBackends(t *testing.T) {
	called := ""
	s := New(Options{
		Registry:  registry.New(10 * time.Second),
		Scheduler: scheduler.New(scheduler.DefaultPolicy()),
		Factory: func(_ capability.Node, backendName string) (backend.Backend, error) {
			called = backendName
			return backend.NewFake([]string{"bitnet-b1.58"}, "ok"), nil
		},
	})

	s.reg.Upsert(capability.Node{
		ID:       "ollama-cold",
		Presence: capability.PresenceFree,
		Caps: capability.Capabilities{
			GPUs:      []capability.GPUInfo{{Vendor: capability.VendorNVIDIA, VRAMTotalMB: 24000, VRAMFreeMB: 24000}},
			Backends:  []string{"ollama"},
			Endpoints: map[string]string{"ollama": "http://127.0.0.1:11434"},
		},
	})
	s.reg.Upsert(capability.Node{
		ID:       "bitnet-warm",
		Presence: capability.PresenceFree,
		Caps: capability.Capabilities{
			Backends:     []string{"bitnet-cpp"},
			LoadedModels: []string{"bitnet-b1.58"},
			Endpoints:    map[string]string{"bitnet-cpp": "http://127.0.0.1:8081"},
		},
	})

	if _, nodeID, err := s.Route(context.Background(), "bitnet-b1.58"); err != nil {
		t.Fatalf("route devrait réussir via modèle déjà chargé: %v", err)
	} else if nodeID != "bitnet-warm" {
		t.Fatalf("node inattendu: %q", nodeID)
	}
	if called != "bitnet-cpp" {
		t.Fatalf("backend appelé = %q, attendu bitnet-cpp", called)
	}
}

func TestListNodesEndpoint(t *testing.T) {
	s := newTestServer(AllowAll{})
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	registerNode(t, srv, freeNode("n1"))

	resp, err := http.Get(srv.URL + "/internal/v1/nodes")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var nodes []capability.Node
	if err := json.NewDecoder(resp.Body).Decode(&nodes); err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 1 || nodes[0].ID != "n1" {
		t.Fatalf("nodes = %+v", nodes)
	}
}

func TestRouteNoNodes(t *testing.T) {
	s := newTestServer(AllowAll{})
	_, _, err := s.Route(context.Background(), "llama3")
	if err == nil {
		t.Fatal("attendu une erreur sans node enrôlé")
	}
}

func TestAuthRequired(t *testing.T) {
	s := newTestServer(StaticToken{Token: "secret"})
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	registerNode(t, srv, freeNode("n1"))

	body := `{"model":"llama3","messages":[{"role":"user","content":"hi"}]}`

	// Sans token → 401.
	resp, _ := http.Post(srv.URL+"/v1/chat/completions", "application/json", strings.NewReader(body))
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("sans token: statut = %d, attendu 401", resp.StatusCode)
	}

	// Avec token → OK.
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer secret")
	req.Header.Set("Content-Type", "application/json")
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("avec token: statut = %d, attendu 200", resp2.StatusCode)
	}
}

func TestInternalEndpointsRequireAuth(t *testing.T) {
	s := newTestServer(StaticToken{Token: "secret"})
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()

	b, _ := json.Marshal(freeNode("intrus"))
	resp, err := http.Post(srv.URL+"/internal/v1/heartbeat", "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("heartbeat sans token: statut = %d, attendu 401", resp.StatusCode)
	}
	if _, ok := s.reg.Get("intrus"); ok {
		t.Fatal("un heartbeat non authentifié ne doit pas enrôler de node")
	}
}

func TestRouteSkipsExcludedNode(t *testing.T) {
	s := newTestServer(AllowAll{})
	n1 := freeNode("n1")
	n1.Caps.GPUs[0].VRAMFreeMB = 22000
	n2 := freeNode("n2")
	n2.Caps.GPUs[0].VRAMFreeMB = 12000
	s.reg.Upsert(n1)
	s.reg.Upsert(n2)

	if _, nodeID, err := s.Route(context.Background(), "llama3", "n1"); err != nil {
		t.Fatal(err)
	} else if nodeID != "n2" {
		t.Fatalf("node choisi = %q, attendu n2", nodeID)
	}
}

func TestRouteReservationsSpreadConcurrentRequests(t *testing.T) {
	s := newTestServer(AllowAll{})
	s.reg.Upsert(freeNode("n1"))
	s.reg.Upsert(freeNode("n2"))

	_, first, err := s.Route(context.Background(), "llama3")
	if err != nil {
		t.Fatal(err)
	}
	_, second, err := s.Route(context.Background(), "llama3")
	if err != nil {
		t.Fatal(err)
	}
	if first != "n1" || second != "n2" {
		t.Fatalf("réservations concurrentes = %q puis %q, attendu n1 puis n2", first, second)
	}

	nodes := s.nodesWithRouteLoad()
	for _, node := range nodes {
		if node.InflightRequests != 1 {
			t.Fatalf("node %s: inflight = %d, attendu 1", node.ID, node.InflightRequests)
		}
	}
	s.ObserveRouteResult(first, "llama3", nil)
	s.ObserveRouteResult(second, "llama3", nil)
	for _, node := range s.nodesWithRouteLoad() {
		if node.InflightRequests != 0 {
			t.Fatalf("node %s non libéré: inflight = %d", node.ID, node.InflightRequests)
		}
	}
}

func TestFailedRouteEntersPerModelCooldown(t *testing.T) {
	now := time.Date(2026, 7, 22, 9, 0, 0, 0, time.UTC)
	s := New(Options{
		Registry:        registry.New(time.Minute),
		Scheduler:       scheduler.New(scheduler.DefaultPolicy()),
		FailureCooldown: 30 * time.Second,
		Now:             func() time.Time { return now },
		Factory: func(capability.Node, string) (backend.Backend, error) {
			return backend.NewFake([]string{"llama3", "mistral"}, "ok"), nil
		},
	})
	n1 := freeNode("n1")
	n1.Caps.LoadedModels = []string{"llama3", "mistral"}
	n1.Caps.GPUs[0].VRAMFreeMB = 22000
	n2 := freeNode("n2")
	n2.Caps.LoadedModels = []string{"llama3", "mistral"}
	n2.Caps.GPUs[0].VRAMFreeMB = 12000
	s.reg.Upsert(n1)
	s.reg.Upsert(n2)

	s.ObserveRouteResult("n1", "llama3", errors.New("ollama indisponible"))
	if _, nodeID, err := s.Route(context.Background(), "llama3"); err != nil {
		t.Fatal(err)
	} else if nodeID != "n2" {
		t.Fatalf("pendant cooldown: node = %q, attendu n2", nodeID)
	}
	if _, nodeID, err := s.Route(context.Background(), "mistral"); err != nil {
		t.Fatal(err)
	} else if nodeID != "n1" {
		t.Fatalf("cooldown d'un autre modèle: node = %q, attendu n1", nodeID)
	}

	now = now.Add(31 * time.Second)
	if _, nodeID, err := s.Route(context.Background(), "llama3"); err != nil {
		t.Fatal(err)
	} else if nodeID != "n1" {
		t.Fatalf("après cooldown: node = %q, attendu n1", nodeID)
	}
}

func TestGatewayFailsOverAndCoolsFailedNode(t *testing.T) {
	s := New(Options{
		Registry:        registry.New(time.Minute),
		Scheduler:       scheduler.New(scheduler.DefaultPolicy()),
		FailureCooldown: time.Minute,
		Factory: func(n capability.Node, _ string) (backend.Backend, error) {
			be := backend.NewFake([]string{"llama3"}, "secours")
			if n.ID == "n1" {
				be.FailWith = errors.New("backend cassé")
			}
			return be, nil
		},
	})
	n1 := freeNode("n1")
	n1.Caps.GPUs[0].VRAMFreeMB = 22000
	n2 := freeNode("n2")
	n2.Caps.GPUs[0].VRAMFreeMB = 12000
	s.reg.Upsert(n1)
	s.reg.Upsert(n2)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()

	body := `{"model":"llama3","messages":[{"role":"user","content":"hi"}]}`
	resp, err := http.Post(srv.URL+"/v1/chat/completions", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chat après failover: statut = %d", resp.StatusCode)
	}
	if _, nodeID, err := s.Route(context.Background(), "llama3"); err != nil {
		t.Fatal(err)
	} else if nodeID != "n2" {
		t.Fatalf("le node cassé devrait être en cooldown, choisi = %q", nodeID)
	}
}
