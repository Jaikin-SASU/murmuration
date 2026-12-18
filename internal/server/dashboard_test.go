package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDashboardSeparatesPublicShellFromPrivateData(t *testing.T) {
	h := New(Options{Auth: StaticToken{Token: "test-key"}}).Handler()
	for _, tc := range []struct {
		path string
		code int
	}{{"/dashboard", 200}, {"/metrics", 401}, {"/internal/v1/nodes", 401}} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if w.Code != tc.code || strings.Contains(w.Body.String(), "test-key") {
			t.Fatal(tc.path, w.Code)
		}
		if tc.path == "/dashboard" && (!strings.Contains(w.Body.String(), "Murmuration") || w.Header().Get("Content-Security-Policy") == "") {
			t.Fatal("missing shell or CSP")
		}
	}
}
