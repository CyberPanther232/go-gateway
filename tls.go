package main

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"
	"os"
	"slices"
)

// TLSConfig makes the gateway serve HTTPS
type TLSConfig struct {
	CertFile     string `yaml:"cert_file"`
	KeyFile      string `yaml:"key_file"`
	ClientCAFile string `yaml:"client_ca_file"`
}

type MTLSConfig struct {
	AllowedNames []string `yaml:"allowed_names"`
}

func (c TLSConfig) enabled() bool {
	return c.CertFile != ""
}

func validateTLSConfig(c TLSConfig) error {
	if (c.CertFile == "") != (c.KeyFile == "") || (c.ClientCAFile != "" && c.CertFile == "") {
		return &Error{message: "SYNTAX ERROR: 'tls' needs both 'cert_file' and 'key_file'"}
	}
	return nil
}

func newServerTLSConfig(c TLSConfig) (*tls.Config, error) {
	config := &tls.Config{MinVersion: tls.VersionTLS12}
	if c.ClientCAFile == "" {
		return config, nil
	}

	data, err := os.ReadFile(c.ClientCAFile)
	if err != nil {
		return nil, fmt.Errorf("error reading 'tls.client_ca_file': %w", err)
	}
	config.ClientCAs = x509.NewCertPool()
	if !config.ClientCAs.AppendCertsFromPEM(data) {
		return nil, fmt.Errorf("no certificates found in '%s'", c.ClientCAFile)
	}
	// Optional at the TLS layer so services using other auth methods can share the port
	config.ClientAuth = tls.VerifyClientCertIfGiven
	return config, nil
}

// requireClientCert requires a certificate that the TLS handshake verified
func requireClientCert(config MTLSConfig) authMiddleware {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 {
				unauthorized(w, "")
				return
			}

			cert := r.TLS.VerifiedChains[0][0]
			names := append([]string{cert.Subject.CommonName}, cert.DNSNames...)
			allowed := func(name string) bool { return slices.Contains(config.AllowedNames, name) }
			if len(config.AllowedNames) > 0 && !slices.ContainsFunc(names, allowed) {
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
			next(w, r)
		}
	}
}
