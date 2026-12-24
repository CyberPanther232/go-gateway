package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHealthHandler(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, healthPath, nil)
	res := httptest.NewRecorder()
	handleHealth(res, req)

	if res.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", res.Code, http.StatusOK)
	}
	if got := strings.TrimSpace(res.Body.String()); got != "ok" {
		t.Errorf("body = %q, want %q", got, "ok")
	}
	// A cached health response would keep reporting a gateway that has stopped
	if got := res.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want %q", got, "no-store")
	}
}

func TestConfigurationPortDefault(t *testing.T) {
	tests := []struct {
		name, port, want string
	}{
		{"unset falls back", "", "8080"},
		{"configured is kept", "9000", "9000"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := (Configuration{Port: tt.port}).port(); got != tt.want {
				t.Errorf("port() = %q, want %q", got, tt.want)
			}
		})
	}
}

// The health endpoint must not shadow a path the configuration defines,
// because registering the same pattern twice panics
func TestRegisterHealthRouteSkipsConfiguredPath(t *testing.T) {
	config := &Configuration{Services: []Service{{
		Routes: []Route{{Paths: []Path{{Name: healthPath}}}},
	}}}

	// Registering twice would panic if the configured path were not detected
	registerHealthRoute(config)
	registerHealthRoute(config)
}
