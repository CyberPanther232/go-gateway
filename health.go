package main

import (
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"time"
)

const (
	healthPath         = "/healthz"
	healthCheckTimeout = 5 * time.Second
)

// handleHealth reports that the gateway is listening. It is deliberately
// unauthenticated, so it only states that this process is up and says nothing
// about the services behind it or the configuration it loaded.
func handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	fmt.Fprintln(w, "ok")
}

// registerHealthRoute adds the health endpoint, unless config.yml already
// defines that path. Registering the same pattern twice would panic, and a
// configured route is the more specific instruction of the two.
func registerHealthRoute(config *Configuration) {
	for _, service := range config.Services {
		for _, route := range service.Routes {
			for _, path := range route.Paths {
				if path.Name == healthPath {
					fmt.Printf("Note: config.yml defines '%s', so the built-in health endpoint is disabled\n", healthPath)
					return
				}
			}
		}
	}
	// A "GET /healthz" pattern makes other methods return 405
	http.HandleFunc("GET "+healthPath, handleHealth)
}

// runHealthCheck probes the health endpoint over the loopback interface. It
// backs the container HEALTHCHECK, so a non-nil error means "unhealthy".
func runHealthCheck() error {
	config, err := loadConfiguration()
	if err != nil {
		return err
	}

	scheme, client := "http", &http.Client{Timeout: healthCheckTimeout}
	if config.TLS.enabled() {
		// The probe reaches this same process over loopback, so verifying the
		// certificate's name and issuer would prove nothing it does not know
		scheme = "https"
		client.Transport = &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
	}

	url := scheme + "://" + net.JoinHostPort("127.0.0.1", config.port()) + healthPath
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s returned HTTP %d", url, resp.StatusCode)
	}
	return nil
}
