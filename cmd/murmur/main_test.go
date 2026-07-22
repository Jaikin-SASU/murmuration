package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	serverpkg "github.com/Jaikin-SASU/murmuration/internal/server"
	"github.com/Jaikin-SASU/murmuration/internal/version"
	"github.com/Jaikin-SASU/murmuration/pkg/backend"
	"github.com/Jaikin-SASU/murmuration/pkg/capability"
	"github.com/Jaikin-SASU/murmuration/pkg/registry"
	"github.com/Jaikin-SASU/murmuration/pkg/scheduler"
)

func TestRunVersion(t *testing.T) {
	var out bytes.Buffer
	if err := run(context.Background(), []string{"version"}, &out, &out); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out.String()); got != version.Version {
		t.Fatalf("version = %q, attendu %q", got, version.Version)
	}
}

func TestRunCommandHelpIsSuccessful(t *testing.T) {
	var out bytes.Buffer
	if err := run(context.Background(), []string{"agent", "--help"}, &out, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "-server") {
		t.Fatalf("aide inattendue: %s", out.String())
	}
}

func TestParseServerConfig(t *testing.T) {
	cfg, err := parseServerConfig([]string{"--addr", "127.0.0.1:9090", "--token", "secret"}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.addr != "127.0.0.1:9090" || cfg.token != "secret" {
		t.Fatalf("config inattendue: %+v", cfg)
	}
}

func TestParseAgentConfig(t *testing.T) {
	cfg, err := parseAgentConfig([]string{
		"--server", "http://control:8080/",
		"--hostname", "poste-01",
		"--presence", "free",
		"--interval", "5s",
		"--gpu-vendor", "nvidia",
		"--gpu-vram-mb", "24000",
	}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.serverURL != "http://control:8080" || cfg.nodeID != "poste-01" {
		t.Fatalf("identité inattendue: %+v", cfg)
	}
	if cfg.presence != capability.PresenceFree || cfg.interval != 5*time.Second {
		t.Fatalf("runtime inattendu: %+v", cfg)
	}
	if !cfg.manualGPU || cfg.gpuVendor != capability.VendorNVIDIA || cfg.gpuFreeVRAMMB != 24000 {
		t.Fatalf("override GPU inattendu: %+v", cfg)
	}
}

func TestParseAgentConfigRejectsUnsafeInput(t *testing.T) {
	tests := [][]string{
		{},
		{"--server", "control:8080"},
		{"--server", "http://control:8080", "--presence", "absent"},
		{"--server", "http://control:8080", "--gpu-vendor", "nvidia"},
		{"--server", "http://control:8080", "--interval", "0s"},
	}
	for _, args := range tests {
		if _, err := parseAgentConfig(args, &bytes.Buffer{}); err == nil {
			t.Errorf("config devrait être refusée: %v", args)
		}
	}
}

func TestRunServerStopsWithContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out bytes.Buffer
	if err := runServer(ctx, serverConfig{addr: "127.0.0.1:0", token: "secret"}, &out); err != nil {
		t.Fatal(err)
	}
}

func TestInferenceProxyRequiresToken(t *testing.T) {
	target, _ := url.Parse("http://127.0.0.1:11434")
	h := newInferenceHandler(target, "secret")
	req := httptest.NewRequest(http.MethodPost, "http://agent/api/chat", strings.NewReader(`{}`))
	rec := httptest.NewRecorder()

	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("statut = %d, attendu 401", rec.Code)
	}
}

func TestInferenceProxyOnlyExposesChat(t *testing.T) {
	target, _ := url.Parse("http://127.0.0.1:11434")
	h := newInferenceHandler(target, "")
	req := httptest.NewRequest(http.MethodGet, "http://agent/api/tags", nil)
	rec := httptest.NewRecorder()

	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("statut = %d, attendu 404", rec.Code)
	}
}

func TestResolveAdvertiseURLFromListener(t *testing.T) {
	got, err := resolveAdvertiseURL("", "http://control:8080", &net.TCPAddr{IP: net.ParseIP("192.0.2.10"), Port: 11435})
	if err != nil {
		t.Fatal(err)
	}
	if got != "http://192.0.2.10:11435" {
		t.Fatalf("URL annoncée = %q", got)
	}
}

func TestSecuredDistributedPathEndToEnd(t *testing.T) {
	ollama := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/chat" {
			t.Fatalf("chemin Ollama = %q", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "" {
			t.Fatalf("le token inter-node ne doit pas être transmis à Ollama: %q", got)
		}
		_, _ = io.WriteString(w, "{\"message\":{\"content\":\"Bonjour\"}}\n")
		_, _ = io.WriteString(w, "{\"done\":true,\"prompt_eval_count\":2,\"eval_count\":1}\n")
	}))
	defer ollama.Close()
	ollamaURL, _ := url.Parse(ollama.URL)

	proxy := httptest.NewServer(newInferenceHandler(ollamaURL, "secret"))
	defer proxy.Close()

	control := serverpkg.New(serverpkg.Options{
		Registry:  registry.New(10 * time.Second),
		Scheduler: scheduler.New(scheduler.DefaultPolicy()),
		Auth:      serverpkg.StaticToken{Token: "secret"},
		Factory: func(n capability.Node, name string) (backend.Backend, error) {
			be, err := serverpkg.DefaultBackendFactory(n, name)
			if err != nil {
				return nil, err
			}
			be.(*backend.Ollama).WithBearerToken("secret")
			return be, nil
		},
	})
	controlHTTP := httptest.NewServer(control.Handler())
	defer controlHTTP.Close()

	node := capability.Node{
		ID:       "poste-01",
		Presence: capability.PresenceFree,
		Caps: capability.Capabilities{
			Backends:     []string{"ollama"},
			LoadedModels: []string{"llama3"},
			Endpoints:    map[string]string{"ollama": proxy.URL},
		},
	}
	heartbeat, _ := json.Marshal(node)
	req, _ := http.NewRequest(http.MethodPost, controlHTTP.URL+"/internal/v1/heartbeat", bytes.NewReader(heartbeat))
	req.Header.Set("Authorization", "Bearer secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("heartbeat: statut = %d", resp.StatusCode)
	}

	chat := `{"model":"llama3","messages":[{"role":"user","content":"Salut"}]}`
	req, _ = http.NewRequest(http.MethodPost, controlHTTP.URL+"/v1/chat/completions", strings.NewReader(chat))
	req.Header.Set("Authorization", "Bearer secret")
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !bytes.Contains(body, []byte("Bonjour")) {
		t.Fatalf("chat: statut=%d body=%s", resp.StatusCode, body)
	}
}
