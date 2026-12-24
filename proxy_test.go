package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestProxyForwarding(t *testing.T) {
	// Each upstream reports what it received
	echo := func(name string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, "%s %s key=%q", name, r.URL.RequestURI(), r.Header.Get(apiKeyHeader))
		}))
	}
	primary, other := echo("primary"), echo("other")
	defer primary.Close()
	defer other.Close()

	tests := []struct {
		name, base, pattern, target, request, want string
	}{
		{"passthru keeps path and query", primary.URL + "/", "/api/chat", "", "/api/chat?a=1", `primary /api/chat?a=1 key=""`},
		{"passthru base without slash", primary.URL, "/api/chat", "", "/api/chat", `primary /api/chat key=""`},
		{"passthru adds base path", primary.URL + "/v1", "/items/", "", "/items/", `primary /v1/items/ key=""`},
		{"mapped to path", primary.URL, "/models", "/api/tags", "/models?a=1", `primary /api/tags?a=1 key=""`},
		{"mapped subtree keeps remainder", primary.URL, "/openai/", "/v1/", "/openai/models/a%2Fb", `primary /v1/models/a%2Fb key=""`},
		{"mapped subtree root", primary.URL, "/openai/", "/v1", "/openai/", `primary /v1 key=""`},
		{"mapped to full URL", primary.URL, "/status", other.URL + "/health?full=1", "/status?a=1", `other /health?full=1&a=1 key=""`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := newProxyHandler(Service{APIEndpointURL: tt.base}, Path{Name: tt.pattern, Target: tt.target})
			req := httptest.NewRequest(http.MethodGet, tt.request, nil)
			req.Header.Set(apiKeyHeader, "secret")
			res := httptest.NewRecorder()
			handler(res, req)

			if body, _ := io.ReadAll(res.Body); string(body) != tt.want {
				t.Errorf("got %d %q, want %q", res.Code, body, tt.want)
			}
		})
	}

	t.Run("encoded traversal is rejected", func(t *testing.T) {
		handler := newProxyHandler(Service{APIEndpointURL: primary.URL}, Path{Name: "/items/"})
		res := httptest.NewRecorder()
		handler(res, httptest.NewRequest(http.MethodGet, "/items/..%2Fadmin", nil))

		if res.Code != http.StatusBadRequest {
			t.Errorf("got status %d, want %d", res.Code, http.StatusBadRequest)
		}
	})
}
