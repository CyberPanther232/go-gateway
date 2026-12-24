package main

import (
	"crypto/subtle"
	"net/http"
	"os"
)

const (
	apiKeyEnvVar = "API_KEY"
	apiKeyHeader = "X-API-Key"
)

func validateApiKeyAuth() (bool, *Error) {
	if os.Getenv(apiKeyEnvVar) == "" {
		return false, &Error{message: "AUTH ERROR: API_KEY environment variable is not set"}
	}
	return true, nil
}

// requireApiKey only calls next when the request carries the expected key
func requireApiKey(next http.HandlerFunc) http.HandlerFunc {
	expected := []byte(os.Getenv(apiKeyEnvVar))
	return func(w http.ResponseWriter, r *http.Request) {
		// Constant-time comparison avoids leaking the key through response timing
		if subtle.ConstantTimeCompare([]byte(r.Header.Get(apiKeyHeader)), expected) != 1 {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}
