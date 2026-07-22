package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Jaikin-SASU/murmuration/pkg/backend"
)

type fakeRouter struct {
	be      backend.Backend
	models  []string
	err     error
	routeFn func(excluded []string) (backend.Backend, string, error)
}

func (f fakeRouter) Route(_ context.Context, _ string, excluded ...string) (backend.Backend, string, error) {
	if f.routeFn != nil {
		return f.routeFn(excluded)
	}
	if f.err != nil {
		return nil, "", f.err
	}
	return f.be, "node-1", nil
}
func (f fakeRouter) Models(context.Context) []string { return f.models }

func TestChatCompletionBuffered(t *testing.T) {
	g := New(fakeRouter{be: backend.NewFake([]string{"llama3"}, "Bon", "jour")})
	srv := httptest.NewServer(g.Handler())
	defer srv.Close()

	body := `{"model":"llama3","messages":[{"role":"user","content":"salut"}]}`
	resp, err := http.Post(srv.URL+"/v1/chat/completions", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("statut = %d", resp.StatusCode)
	}

	var out completion
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if len(out.Choices) != 1 || out.Choices[0].Message == nil {
		t.Fatalf("réponse inattendue: %+v", out)
	}
	if out.Choices[0].Message.Content != "Bonjour" {
		t.Fatalf("contenu = %q, attendu Bonjour", out.Choices[0].Message.Content)
	}
	if out.Object != "chat.completion" {
		t.Errorf("object = %q", out.Object)
	}
}

func TestChatCompletionStreaming(t *testing.T) {
	g := New(fakeRouter{be: backend.NewFake([]string{"llama3"}, "A", "B")})
	srv := httptest.NewServer(g.Handler())
	defer srv.Close()

	body := `{"model":"llama3","stream":true,"messages":[{"role":"user","content":"x"}]}`
	resp, err := http.Post(srv.URL+"/v1/chat/completions", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("Content-Type = %q", ct)
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	stream := string(raw)
	if !strings.Contains(stream, "chat.completion.chunk") {
		t.Error("flux sans chunk")
	}
	if !strings.Contains(stream, "data: [DONE]") {
		t.Error("flux sans marqueur [DONE]")
	}
}

func TestChatNoCapacity(t *testing.T) {
	g := New(fakeRouter{err: context.DeadlineExceeded})
	srv := httptest.NewServer(g.Handler())
	defer srv.Close()

	body := `{"model":"llama3","messages":[{"role":"user","content":"x"}]}`
	resp, err := http.Post(srv.URL+"/v1/chat/completions", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("statut = %d, attendu 503", resp.StatusCode)
	}
}

func TestChatValidation(t *testing.T) {
	g := New(fakeRouter{be: backend.NewFake(nil)})
	srv := httptest.NewServer(g.Handler())
	defer srv.Close()

	resp, err := http.Post(srv.URL+"/v1/chat/completions", "application/json", strings.NewReader(`{"messages":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("statut = %d, attendu 400", resp.StatusCode)
	}
}

func TestModels(t *testing.T) {
	g := New(fakeRouter{models: []string{"llama3", "mistral"}})
	srv := httptest.NewServer(g.Handler())
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/v1/models")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	json.NewDecoder(resp.Body).Decode(&out)
	if len(out.Data) != 2 {
		t.Fatalf("attendu 2 modèles, obtenu %d", len(out.Data))
	}
}

func TestBufferedChatRetriesAnotherNode(t *testing.T) {
	failed := backend.NewFake([]string{"llama3"})
	failed.FailWith = context.DeadlineExceeded
	calls := 0
	router := fakeRouter{routeFn: func(excluded []string) (backend.Backend, string, error) {
		calls++
		if len(excluded) == 0 {
			return failed, "node-1", nil
		}
		if len(excluded) != 1 || excluded[0] != "node-1" {
			t.Fatalf("exclusions = %v", excluded)
		}
		return backend.NewFake([]string{"llama3"}, "secours"), "node-2", nil
	}}
	g := New(router)
	srv := httptest.NewServer(g.Handler())
	defer srv.Close()

	body := `{"model":"llama3","messages":[{"role":"user","content":"x"}]}`
	resp, err := http.Post(srv.URL+"/v1/chat/completions", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), "secours") {
		t.Fatalf("statut=%d body=%s", resp.StatusCode, raw)
	}
	if calls != 2 {
		t.Fatalf("routes appelées %d fois, attendu 2", calls)
	}
}

func TestStreamingChatRetriesBeforeFirstToken(t *testing.T) {
	failed := backend.NewFake([]string{"llama3"})
	failed.FailWith = context.DeadlineExceeded
	calls := 0
	g := New(fakeRouter{routeFn: func([]string) (backend.Backend, string, error) {
		calls++
		if calls == 1 {
			return failed, "node-1", nil
		}
		return backend.NewFake([]string{"llama3"}, "ok"), "node-2", nil
	}})
	srv := httptest.NewServer(g.Handler())
	defer srv.Close()

	body := `{"model":"llama3","stream":true,"messages":[{"role":"user","content":"x"}]}`
	resp, err := http.Post(srv.URL+"/v1/chat/completions", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(raw), `"content":"ok"`) || !strings.Contains(string(raw), "[DONE]") {
		t.Fatalf("stream inattendu: %s", raw)
	}
	if calls != 2 {
		t.Fatalf("routes appelées %d fois, attendu 2", calls)
	}
}

type partialFailureBackend struct{}

func (partialFailureBackend) Name() string                    { return "partial-failure" }
func (partialFailureBackend) Available(context.Context) error { return nil }
func (partialFailureBackend) ListModels(context.Context) ([]string, error) {
	return []string{"llama3"}, nil
}
func (partialFailureBackend) Generate(_ context.Context, _ backend.GenerateRequest, onChunk func(backend.Chunk) error) (backend.Usage, error) {
	if err := onChunk(backend.Chunk{Content: "début"}); err != nil {
		return backend.Usage{}, err
	}
	return backend.Usage{}, context.DeadlineExceeded
}

func TestStreamingChatDoesNotRetryAfterFirstToken(t *testing.T) {
	calls := 0
	g := New(fakeRouter{routeFn: func([]string) (backend.Backend, string, error) {
		calls++
		return partialFailureBackend{}, "node-1", nil
	}})
	srv := httptest.NewServer(g.Handler())
	defer srv.Close()

	body := `{"model":"llama3","stream":true,"messages":[{"role":"user","content":"x"}]}`
	resp, err := http.Post(srv.URL+"/v1/chat/completions", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(raw), "début") || !strings.Contains(string(raw), `"error"`) {
		t.Fatalf("stream inattendu: %s", raw)
	}
	if calls != 1 {
		t.Fatalf("une réponse partielle ne doit pas être rejouée, routes=%d", calls)
	}
}
