package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

// send runs one request through a middleware. The handler behind it reports
// the Authorization header and body that would be forwarded upstream.
func send(authenticate authMiddleware, header, value, body string) (int, string) {
	handler := authenticate(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		io.WriteString(w, r.Header.Get("Authorization")+string(data))
	})
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	if header != "" {
		req.Header.Set(header, value)
	}
	res := httptest.NewRecorder()
	handler(res, req)
	return res.Code, res.Body.String()
}

func signedToken(t *testing.T, method jwt.SigningMethod, key any, claims jwt.MapClaims) string {
	t.Helper()
	token, err := jwt.NewWithClaims(method, claims).SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	return "Bearer " + token
}

func expectStatus(t *testing.T, authenticate authMiddleware, header, value string, want int) {
	t.Helper()
	code, forwarded := send(authenticate, header, value, "")
	if code != want {
		t.Errorf("got status %d, want %d (%.20q)", code, want, value)
	}
	if code == http.StatusOK && forwarded != "" {
		t.Errorf("credential was forwarded upstream: %q", forwarded)
	}
}

func TestBasicAuth(t *testing.T) {
	hash, err := bcrypt.GenerateFromPassword([]byte("s3cret"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(basicUsersEnvVar, "alice:"+string(hash))
	authenticate, err := newBasicAuth()
	if err != nil {
		t.Fatal(err)
	}

	basic := func(credentials string) string {
		return "Basic " + base64.StdEncoding.EncodeToString([]byte(credentials))
	}
	expectStatus(t, authenticate, "Authorization", basic("alice:s3cret"), 200)
	expectStatus(t, authenticate, "Authorization", basic("alice:wrong"), 401)
	expectStatus(t, authenticate, "Authorization", basic("bob:unused"), 401)
	expectStatus(t, authenticate, "", "", 401)

	t.Setenv(basicUsersEnvVar, "alice:plaintext")
	if _, err := newBasicAuth(); err == nil {
		t.Error("a password that is not a bcrypt hash was accepted")
	}
}

func TestHMACAuth(t *testing.T) {
	t.Setenv(hmacSecretEnvVar, "webhook-secret")
	authenticate, err := newHMACAuth()
	if err != nil {
		t.Fatal(err)
	}
	sign := func(body string) string {
		mac := hmac.New(sha256.New, []byte("webhook-secret"))
		mac.Write([]byte(body))
		return "sha256=" + hex.EncodeToString(mac.Sum(nil))
	}

	if code, got := send(authenticate, hmacHeader, sign(`{"a":1}`), `{"a":1}`); code != 200 || got != `{"a":1}` {
		t.Errorf("valid signature: got %d %q", code, got)
	}
	if code, _ := send(authenticate, hmacHeader, sign(`{"a":1}`), `{"a":2}`); code != 401 {
		t.Errorf("tampered body: got %d", code)
	}
	if code, _ := send(authenticate, hmacHeader, sign(""), ""); code != 401 {
		t.Errorf("empty body: got %d", code)
	}
}

func TestJWTAuth(t *testing.T) {
	secret := strings.Repeat("k", 32)
	t.Setenv(jwtSecretEnvVar, secret)
	authenticate, err := newJWTAuth(JWTConfig{Issuer: "me", Audience: "gateway"})
	if err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour).Unix()
	token := func(key string, claims jwt.MapClaims) string {
		return signedToken(t, jwt.SigningMethodHS256, []byte(key), claims)
	}

	expectStatus(t, authenticate, "Authorization", token(secret, jwt.MapClaims{"iss": "me", "aud": "gateway", "exp": later}), 200)
	expectStatus(t, authenticate, "Authorization", token(secret, jwt.MapClaims{"iss": "me", "aud": "gateway", "exp": 1}), 401)
	expectStatus(t, authenticate, "Authorization", token(secret, jwt.MapClaims{"iss": "me", "aud": "gateway"}), 401)
	expectStatus(t, authenticate, "Authorization", token(secret, jwt.MapClaims{"iss": "me", "aud": "other", "exp": later}), 401)
	expectStatus(t, authenticate, "Authorization", token(strings.Repeat("x", 32), jwt.MapClaims{"iss": "me", "aud": "gateway", "exp": later}), 401)

	t.Run("public key file", func(t *testing.T) {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
		if err != nil {
			t.Fatal(err)
		}
		publicPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
		file := filepath.Join(t.TempDir(), "public.pem")
		if err := os.WriteFile(file, publicPEM, 0o600); err != nil {
			t.Fatal(err)
		}
		authenticate, err := newJWTAuth(JWTConfig{PublicKeyFile: file})
		if err != nil {
			t.Fatal(err)
		}

		expectStatus(t, authenticate, "Authorization", signedToken(t, jwt.SigningMethodES256, key, jwt.MapClaims{"exp": later}), 200)
		// The public key must not work as a shared secret
		expectStatus(t, authenticate, "Authorization", token(string(publicPEM), jwt.MapClaims{"exp": later}), 401)
	})
}

func TestOIDCAuth(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var provider *httptest.Server
	provider = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/keys" {
			encode := base64.RawURLEncoding.EncodeToString
			json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
				"kty": "RSA", "alg": "RS256", "use": "sig",
				"n": encode(key.N.Bytes()), "e": encode(big.NewInt(int64(key.E)).Bytes()),
			}}})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"issuer": provider.URL, "jwks_uri": provider.URL + "/keys"})
	}))
	defer provider.Close()

	authenticate, err := newOIDCAuth(OIDCConfig{Issuer: provider.URL, Audience: "gateway"})
	if err != nil {
		t.Fatal(err)
	}
	token := func(audience string) string {
		return signedToken(t, jwt.SigningMethodRS256, key, jwt.MapClaims{
			"iss": provider.URL, "aud": audience, "exp": time.Now().Add(time.Hour).Unix(),
		})
	}

	expectStatus(t, authenticate, "Authorization", token("gateway"), 200)
	expectStatus(t, authenticate, "Authorization", token("other"), 401)
}

func TestOAuth2Auth(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if id, secret, _ := r.BasicAuth(); id != "gateway" || secret != "client-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.PostFormValue("token") {
		case "good":
			io.WriteString(w, `{"active":true,"scope":"read write"}`)
		case "read-only":
			io.WriteString(w, `{"active":true,"scope":"read"}`)
		default:
			io.WriteString(w, `{"active":false}`)
		}
	}))
	defer server.Close()

	t.Setenv(oauth2ClientIDEnvVar, "gateway")
	t.Setenv(oauth2ClientSecretEnvVar, "client-secret")
	config := OAuth2Config{IntrospectionURL: server.URL, RequiredScopes: []string{"write"}}
	authenticate, err := newOAuth2Auth(config)
	if err != nil {
		t.Fatal(err)
	}

	expectStatus(t, authenticate, "Authorization", "Bearer good", 200)
	expectStatus(t, authenticate, "Authorization", "Bearer read-only", 403)
	expectStatus(t, authenticate, "Authorization", "Bearer revoked", 401)

	server.Close()
	expectStatus(t, authenticate, "Authorization", "Bearer good", 502)
}

func TestMTLSAuth(t *testing.T) {
	newCert := func(name string, parent *tls.Certificate) tls.Certificate {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		template := &x509.Certificate{
			SerialNumber: big.NewInt(time.Now().UnixNano()),
			Subject:      pkix.Name{CommonName: name},
			NotBefore:    time.Now().Add(-time.Hour),
			NotAfter:     time.Now().Add(time.Hour),
			ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		}
		issuer, signer := template, any(key)
		if parent == nil {
			template.IsCA, template.BasicConstraintsValid = true, true
			template.KeyUsage, template.ExtKeyUsage = x509.KeyUsageCertSign, nil
		} else {
			issuer, signer = parent.Leaf, parent.PrivateKey
		}
		der, err := x509.CreateCertificate(rand.Reader, template, issuer, &key.PublicKey, signer)
		if err != nil {
			t.Fatal(err)
		}
		leaf, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}
	}
	ca := newCert("test-ca", nil)
	caFile := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Certificate[0]}), 0o600); err != nil {
		t.Fatal(err)
	}

	tlsConfig, err := newServerTLSConfig(TLSConfig{ClientCAFile: caFile})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(requireClientCert(MTLSConfig{AllowedNames: []string{"partner"}})(
		func(w http.ResponseWriter, r *http.Request) {}))
	server.TLS = tlsConfig
	server.StartTLS()
	defer server.Close()

	for name, want := range map[string]int{"partner": 200, "stranger": 403, "": 401} {
		client := server.Client()
		transport := client.Transport.(*http.Transport).Clone()
		if name != "" {
			transport.TLSClientConfig.Certificates = []tls.Certificate{newCert(name, &ca)}
		}
		res, err := (&http.Client{Transport: transport}).Get(server.URL)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		transport.CloseIdleConnections()
		if res.StatusCode != want {
			t.Errorf("client %q: got status %d, want %d", name, res.StatusCode, want)
		}
	}
}
