package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/term"
)

const (
	authAPIKey = "api-key"
	authBasic  = "basic"
	authHMAC   = "hmac"
	authJWT    = "jwt"
	authOIDC   = "oidc"
	authOAuth2 = "oauth2"
	authMTLS   = "mtls"

	apiKeyEnvVar     = "API_KEY"
	apiKeyHeader     = "X-API-Key"
	basicUsersEnvVar = "BASIC_AUTH_USERS"
	hmacSecretEnvVar = "HMAC_SECRET"
	hmacHeader       = "X-Hub-Signature-256"

	maxSignedBodyBytes = 10 << 20
)

var authMethods = []string{authAPIKey, authBasic, authHMAC, authJWT, authOIDC, authOAuth2, authMTLS}

// authMiddleware only calls next for authenticated requests. It also removes
// the credential it checked, so that it is not forwarded upstream.
type authMiddleware = func(next http.HandlerFunc) http.HandlerFunc

// validateAuthConfig checks the config.yml settings of a service's auth_method
func validateAuthConfig(service Service, tlsConfig TLSConfig) error {
	problem := ""
	switch {
	case !slices.Contains(authMethods, service.AuthMethod):
		problem = fmt.Sprintf("has unsupported 'auth_method' '%s' (supported: %s)", service.AuthMethod, strings.Join(authMethods, ", "))
	case service.AuthMethod == authOIDC && (!isHTTPURL(service.OIDC.Issuer) || service.OIDC.Audience == ""):
		problem = "needs 'oidc.issuer' (a URL) and 'oidc.audience'"
	case service.AuthMethod == authOAuth2 && !isHTTPURL(service.OAuth2.IntrospectionURL):
		problem = "needs 'oauth2.introspection_url'"
	case service.AuthMethod == authMTLS && tlsConfig.ClientCAFile == "":
		problem = "needs top-level 'tls' with 'cert_file', 'key_file' and 'client_ca_file'"
	}
	if problem != "" {
		return &Error{message: fmt.Sprintf("SYNTAX ERROR: Service '%s' %s", service.Name, problem)}
	}
	return nil
}

// newAuthMiddleware loads the secrets and keys for a service's auth_method
func newAuthMiddleware(service Service) (authMiddleware, error) {
	switch service.AuthMethod {
	case authAPIKey:
		if ok, err := validateApiKeyAuth(); !ok {
			return nil, err
		}
		return requireApiKey, nil
	case authBasic:
		return newBasicAuth()
	case authHMAC:
		return newHMACAuth()
	case authJWT:
		return newJWTAuth(service.JWT)
	case authOIDC:
		return newOIDCAuth(service.OIDC)
	case authOAuth2:
		return newOAuth2Auth(service.OAuth2)
	case authMTLS:
		return requireClientCert(service.MTLS), nil
	}
	return nil, fmt.Errorf("unsupported auth_method %q", service.AuthMethod)
}

func unauthorized(w http.ResponseWriter, challenge string) {
	if challenge != "" {
		w.Header().Set("WWW-Authenticate", challenge)
	}
	http.Error(w, "Unauthorized", http.StatusUnauthorized)
}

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
			unauthorized(w, "")
			return
		}
		r.Header.Del(apiKeyHeader)
		next(w, r)
	}
}

// newBasicAuth reads "user:bcrypt-hash" pairs, separated by commas
func newBasicAuth() (authMiddleware, error) {
	users := map[string][]byte{}
	for _, entry := range strings.Split(os.Getenv(basicUsersEnvVar), ",") {
		user, hash, found := strings.Cut(strings.TrimSpace(entry), ":")
		if _, err := bcrypt.Cost([]byte(hash)); !found || user == "" || err != nil {
			return nil, fmt.Errorf("%s must be set to user:bcrypt-hash pairs (create a hash with 'go run . hash-password')", basicUsersEnvVar)
		}
		users[user] = []byte(hash)
	}

	// Checked for unknown users, so response timing does not reveal which names exist
	dummyHash, err := bcrypt.GenerateFromPassword([]byte("unused"), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}

	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			user, password, ok := r.BasicAuth()
			hash, known := users[user]
			if !known {
				hash = dummyHash
			}
			if !ok || bcrypt.CompareHashAndPassword(hash, []byte(password)) != nil || !known {
				unauthorized(w, `Basic realm="go-gateway"`)
				return
			}
			r.Header.Del("Authorization")
			next(w, r)
		}
	}, nil
}

// hashPassword prompts for a password and prints the hash for BASIC_AUTH_USERS
func hashPassword() error {
	fmt.Fprint(os.Stderr, "Password: ")
	password, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return err
	}
	if len(password) == 0 {
		return errors.New("password must not be empty")
	}
	hash, err := bcrypt.GenerateFromPassword(password, bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	fmt.Println(string(hash))
	return nil
}

// newHMACAuth verifies GitHub-style webhook signatures: "sha256=<hex HMAC of body>"
func newHMACAuth() (authMiddleware, error) {
	secret := []byte(os.Getenv(hmacSecretEnvVar))
	if len(secret) == 0 {
		return nil, fmt.Errorf("%s environment variable is not set", hmacSecretEnvVar)
	}

	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxSignedBodyBytes))
			if err != nil {
				var tooLarge *http.MaxBytesError
				if errors.As(err, &tooLarge) {
					http.Error(w, "Request Entity Too Large", http.StatusRequestEntityTooLarge)
				} else {
					http.Error(w, "Bad Request", http.StatusBadRequest)
				}
				return
			}

			mac := hmac.New(sha256.New, secret)
			mac.Write(body)
			expected := "sha256=" + hex.EncodeToString(mac.Sum(nil))
			// An empty body always has the same signature, which would act as a permanent password
			if len(body) == 0 || !hmac.Equal([]byte(r.Header.Get(hmacHeader)), []byte(expected)) {
				unauthorized(w, "")
				return
			}

			r.Header.Del(hmacHeader)
			r.Body = io.NopCloser(bytes.NewReader(body))
			r.ContentLength = int64(len(body))
			r.TransferEncoding = nil
			next(w, r)
		}
	}, nil
}
