package main

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

type Error struct {
	message string
}

func (e *Error) Error() string {
	return e.message
}

type Service struct {
	Name           string       `yaml:"name"`
	Auth           bool         `yaml:"auth"`
	AuthMethod     string       `yaml:"auth_method"`
	JWT            JWTConfig    `yaml:"jwt"`
	OIDC           OIDCConfig   `yaml:"oidc"`
	OAuth2         OAuth2Config `yaml:"oauth2"`
	MTLS           MTLSConfig   `yaml:"mtls"`
	Mode           string       `yaml:"mode"`
	APIEndpointURL string       `yaml:"api_endpoint_url"`
	Routes         []Route      `yaml:"routes"`
}

// mode returns the configured mode, which defaults to passthru
func (s Service) mode() string {
	if s.Mode == "" {
		return modePassthru
	}
	return s.Mode
}

type Route struct {
	Name  string `yaml:"name"`
	Paths []Path `yaml:"paths"`
}

type Path struct {
	Name    string   `yaml:"name"`
	Methods []string `yaml:"methods"`
	Target  string   `yaml:"target"`
}

type Configuration struct {
	Port     string    `yaml:"port"`
	TLS      TLSConfig `yaml:"tls"`
	Services []Service `yaml:"services"`
}

// port returns the configured port, which defaults to 8080
func (c Configuration) port() string {
	if c.Port == "" {
		return "8080"
	}
	return c.Port
}

// Configuration settings for the server
// Reads configuration settings via a YAML file (config.yml)
func loadConfiguration() (*Configuration, error) {
	configData, err := os.ReadFile("config.yml")
	if err != nil {
		return nil, fmt.Errorf("error reading configuration file: %w", err)
	}

	var config Configuration
	if err := yaml.Unmarshal(configData, &config); err != nil {
		return nil, fmt.Errorf("error unmarshalling YAML: %w", err)
	}

	return &config, nil
}

func validateConfiguration(config *Configuration) (bool, error) {
	if len(config.Services) == 0 {
		return false, &Error{message: "SYNTAX ERROR: Services must be specified in the configuration"}
	}
	if err := validateTLSConfig(config.TLS); err != nil {
		return false, err
	}

	for _, service := range config.Services {
		if service.Name == "" {
			return false, &Error{message: "SYNTAX ERROR: A service must have a 'name' specified"}
		}
		if !service.Auth {
			return false, &Error{message: fmt.Sprintf("SYNTAX ERROR: Service '%s' must have 'auth' enabled", service.Name)}
		}
		if service.AuthMethod == "" {
			return false, &Error{message: fmt.Sprintf("SYNTAX ERROR: Service '%s' must specify an 'auth_method'", service.Name)}
		}
		if err := validateAuthConfig(service, config.TLS); err != nil {
			return false, err
		}
		if len(service.Routes) == 0 {
			return false, &Error{message: fmt.Sprintf("SYNTAX ERROR: Service '%s' must define at least one 'route'", service.Name)}
		}
		for _, route := range service.Routes {
			if route.Name == "" {
				return false, &Error{message: fmt.Sprintf("SYNTAX ERROR: Route in service '%s' must have a 'name' specified", service.Name)}
			}
			if len(route.Paths) == 0 {
				return false, &Error{message: fmt.Sprintf("SYNTAX ERROR: Route '%s' in service '%s' must specify at least one 'path'", route.Name, service.Name)}
			}
			for _, path := range route.Paths {
				if !strings.HasPrefix(path.Name, "/") {
					return false, &Error{message: fmt.Sprintf("SYNTAX ERROR: Every path in route '%s' must have a 'name' starting with '/'", route.Name)}
				}
			}
		}
		if err := validateProxyConfig(service); err != nil {
			return false, err
		}
	}
	return true, nil
}

func initiateRoutes(config *Configuration) error {
	for _, service := range config.Services {
		fmt.Printf("Service '%s' requires '%s' authentication\n", service.Name, service.AuthMethod)
		authenticate, err := newAuthMiddleware(service)
		if err != nil {
			return fmt.Errorf("AUTH ERROR: Service '%s': %w", service.Name, err)
		}

		for _, route := range service.Routes {
			for _, path := range route.Paths {
				handler := authenticate(newProxyHandler(service, path))
				if len(path.Methods) == 0 {
					http.HandleFunc(path.Name, handler)
				}
				// A "METHOD /path" pattern makes other methods return 405
				for _, method := range path.Methods {
					http.HandleFunc(strings.ToUpper(method)+" "+path.Name, handler)
				}
			}
		}
	}
	return nil
}

// Main Function
func main() {
	if len(os.Args) > 1 {
		var err error
		switch os.Args[1] {
		case "hash-password":
			err = hashPassword()
		case "healthcheck":
			err = runHealthCheck()
		default:
			err = fmt.Errorf("unknown command %q (supported: hash-password, healthcheck)", os.Args[1])
		}
		if err != nil {
			fmt.Println("Error:", err)
			os.Exit(1)
		}
		return
	}

	// Load and validate configuration settings
	config, err := loadConfiguration()
	if err != nil {
		fmt.Println(err)
		return
	}

	if ok, err := validateConfiguration(config); !ok {
		fmt.Println(err)
		return
	}

	fmt.Println("Configuration validated successfully")
	fmt.Println("Printing configuration settings:")

	for _, service := range config.Services {
		fmt.Printf("  Service: %s (%s -> %s)\n", service.Name, service.mode(), service.APIEndpointURL)
		for _, route := range service.Routes {
			fmt.Printf("    - Route: %s\n", route.Name)
			for _, path := range route.Paths {
				fmt.Printf("        %s %v", path.Name, path.Methods)
				if path.Target != "" {
					fmt.Printf(" -> %s", path.Target)
				}
				fmt.Println()
			}
		}
	}

	port := config.port()

	if err := initiateRoutes(config); err != nil {
		fmt.Println(err)
		return
	}
	registerHealthRoute(config)

	server := &http.Server{Addr: ":" + port, ReadHeaderTimeout: 10 * time.Second}
	if config.TLS.enabled() {
		if server.TLSConfig, err = newServerTLSConfig(config.TLS); err != nil {
			fmt.Println(err)
			return
		}
		fmt.Println("Server starting on port " + port + " (HTTPS)")
		err = server.ListenAndServeTLS(config.TLS.CertFile, config.TLS.KeyFile)
	} else {
		fmt.Println("Server starting on port " + port)
		err = server.ListenAndServe()
	}
	fmt.Println("Server error:", err)
	os.Exit(1)
}
