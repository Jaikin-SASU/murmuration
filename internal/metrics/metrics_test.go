package metrics

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Jaikin-SASU/murmuration/pkg/backend"
)

func TestRegistryExposesCountersAndLabels(t *testing.T) {
	r := New()
	stop := r.Start()
	r.Record(`llama3:8b`, "node-1", 1500*time.Millisecond, true, 2, backend.Usage{PromptTokens: 10, CompletionTokens: 4})
	stop()

	rec := httptest.NewRecorder()
	r.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	out := rec.Body.String()
	for _, want := range []string{
		"murmuration_requests_total 1",
		"murmuration_requests_success_total 1",
		"murmuration_retries_total 2",
		"murmuration_prompt_tokens_total 10",
		"murmuration_completion_tokens_total 4",
		`murmuration_model_requests{model="llama3:8b"} 1`,
		`murmuration_model_duration_seconds{model="llama3:8b"} 1.500000000`,
		`murmuration_node_requests{node="node-1"} 1`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("métriques sans %q:\n%s", want, out)
		}
	}
	if got := r.InFlight(); got != 0 {
		t.Fatalf("inflight = %d", got)
	}
}

func TestRegistryEscapesModelLabel(t *testing.T) {
	r := New()
	r.Record("bad\\model\"x", "node", time.Second, false, 0, backend.Usage{})
	rec := httptest.NewRecorder()
	r.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	if !strings.Contains(rec.Body.String(), `model="bad\\model\"x"`) {
		t.Fatalf("label non échappé: %s", rec.Body.String())
	}
}
