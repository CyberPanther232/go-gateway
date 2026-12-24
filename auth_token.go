package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/golang-jwt/jwt/v5"
)

const (
	jwtSecretEnvVar          = "JWT_SECRET"
	oauth2ClientIDEnvVar     = "OAUTH2_CLIENT_ID"
	oauth2ClientSecretEnvVar = "OAUTH2_CLIENT_SECRET"
)

type JWTConfig struct {
	Issuer        string `yaml:"issuer"`
	Audience      string `yaml:"audience"`
	PublicKeyFile string `yaml:"public_key_file"`
}

type OIDCConfig struct {
	Issuer   string `yaml:"issuer"`
	Audience string `yaml:"audience"`
}

type OAuth2Config struct {
	IntrospectionURL string   `yaml:"introspection_url"`
	RequiredScopes   []string `yaml:"required_scopes"`
}

var (
	errInsufficientScope = errors.New("token is missing a required scope")
	errAuthUnavailable   = errors.New("authorization server is unavailable")

	authHTTPClient = &http.Client{Timeout: 10 * time.Second}
)

// requireBearer accepts a request when verify approves its bearer token
func requireBearer(verify func(ctx context.Context, token string) error) authMiddleware {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
			if !strings.EqualFold(scheme, "Bearer") || token == "" {
				unauthorized(w, "Bearer")
				return
			}

			if err := verify(r.Context(), token); err != nil {
				log.Printf("Authentication failed for %s %s: %v", r.Method, r.URL.Path, err)
				switch {
				case errors.Is(err, errInsufficientScope):
					http.Error(w, "Forbidden", http.StatusForbidden)
				case errors.Is(err, errAuthUnavailable):
					http.Error(w, "Bad Gateway", http.StatusBadGateway)
				default:
					unauthorized(w, `Bearer error="invalid_token"`)
				}
				return
			}

			r.Header.Del("Authorization")
			next(w, r)
		}
	}
}

// newJWTAuth verifies tokens locally, with a public key file or a shared secret
func newJWTAuth(config JWTConfig) (authMiddleware, error) {
	key, methods, err := loadJWTKey(config.PublicKeyFile)
	if err != nil {
		return nil, err
	}

	options := []jwt.ParserOption{jwt.WithValidMethods(methods), jwt.WithExpirationRequired()}
	if config.Issuer != "" {
		options = append(options, jwt.WithIssuer(config.Issuer))
	}
	if config.Audience != "" {
		options = append(options, jwt.WithAudience(config.Audience))
	}
	parser := jwt.NewParser(options...)

	return requireBearer(func(_ context.Context, token string) error {
		_, err := parser.Parse(token, func(*jwt.Token) (any, error) { return key, nil })
		return err
	}), nil
}

// loadJWTKey returns the verification key and the only algorithms allowed with it
func loadJWTKey(publicKeyFile string) (any, []string, error) {
	if publicKeyFile == "" {
		secret := os.Getenv(jwtSecretEnvVar)
		if len(secret) < 32 {
			return nil, nil, fmt.Errorf("%s must be at least 32 characters (or set 'jwt.public_key_file')", jwtSecretEnvVar)
		}
		return []byte(secret), []string{"HS256", "HS384", "HS512"}, nil
	}

	data, err := os.ReadFile(publicKeyFile)
	if err != nil {
		return nil, nil, fmt.Errorf("error reading 'jwt.public_key_file': %w", err)
	}
	if key, err := jwt.ParseRSAPublicKeyFromPEM(data); err == nil {
		return key, []string{"RS256", "RS384", "RS512", "PS256", "PS384", "PS512"}, nil
	}
	if key, err := jwt.ParseECPublicKeyFromPEM(data); err == nil {
		return key, []string{"ES256", "ES384", "ES512"}, nil
	}
	if key, err := jwt.ParseEdPublicKeyFromPEM(data); err == nil {
		return key, []string{"EdDSA"}, nil
	}
	return nil, nil, fmt.Errorf("'%s' is not an RSA, ECDSA or Ed25519 public key in PEM format", publicKeyFile)
}

// newOIDCAuth verifies tokens against the keys published by the provider
func newOIDCAuth(config OIDCConfig) (authMiddleware, error) {
	// The provider keeps this context to refresh its keys, so it must not be cancelled
	ctx := oidc.ClientContext(context.Background(), authHTTPClient)
	provider, err := oidc.NewProvider(ctx, config.Issuer)
	if err != nil {
		return nil, fmt.Errorf("OIDC discovery failed: %w", err)
	}
	verifier := provider.Verifier(&oidc.Config{ClientID: config.Audience})

	return requireBearer(func(ctx context.Context, token string) error {
		_, err := verifier.Verify(ctx, token)
		return err
	}), nil
}

// newOAuth2Auth asks the authorization server about each token (RFC 7662)
func newOAuth2Auth(config OAuth2Config) (authMiddleware, error) {
	clientID, clientSecret := os.Getenv(oauth2ClientIDEnvVar), os.Getenv(oauth2ClientSecretEnvVar)
	if clientID == "" || clientSecret == "" {
		return nil, fmt.Errorf("%s and %s environment variables must be set", oauth2ClientIDEnvVar, oauth2ClientSecretEnvVar)
	}

	return requireBearer(func(ctx context.Context, token string) error {
		form := url.Values{"token": {token}}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, config.IntrospectionURL, strings.NewReader(form.Encode()))
		if err != nil {
			return fmt.Errorf("%w: %v", errAuthUnavailable, err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept", "application/json")
		req.SetBasicAuth(url.QueryEscape(clientID), url.QueryEscape(clientSecret))

		res, err := authHTTPClient.Do(req)
		if err != nil {
			return fmt.Errorf("%w: %v", errAuthUnavailable, err)
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return fmt.Errorf("%w: introspection returned %s", errAuthUnavailable, res.Status)
		}

		var result struct {
			Active bool   `json:"active"`
			Scope  string `json:"scope"`
		}
		if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&result); err != nil {
			return fmt.Errorf("%w: %v", errAuthUnavailable, err)
		}
		if !result.Active {
			return errors.New("token is not active")
		}
		granted := strings.Fields(result.Scope)
		for _, scope := range config.RequiredScopes {
			if !slices.Contains(granted, scope) {
				return fmt.Errorf("%w: %s", errInsufficientScope, scope)
			}
		}
		return nil
	}), nil
}
