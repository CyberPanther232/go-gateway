package main

import (
	"fmt"
	"net/http"
	"os"
	"strings"

	"go.yaml.in/yaml/v3"
)

type Error struct {
	message string
}

func (e *Error) Error() string {
	return e.message
}

type Service struct {
	Name           string  `yaml:"name"`
	Auth           bool    `yaml:"auth"`
	AuthMethod     string  `yaml:"auth_method"`
	Mode           string  `yaml:"mode"`
	APIEndpointURL string  `yaml:"api_endpoint_url"`
	Routes         []Route `yaml:"routes"`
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
	Services []Service `yaml:"services"`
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
		if service.AuthMethod != "api-key" {
			return false, &Error{message: fmt.Sprintf("SYNTAX ERROR: Service '%s' has unsupported 'auth_method' '%s' (supported: api-key)", service.Name, service.AuthMethod)}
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

func initiateRoutes(config *Configuration) {
	for _, service := range config.Services {
		for _, route := range service.Routes {
			for _, path := range route.Paths {

				handler := newProxyHandler(service, path)
				if service.Auth && service.AuthMethod == "api-key" {
					handler = requireApiKey(handler)
				}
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
}

func initiateAuth(config *Configuration) (bool, *Error) {
	for _, service := range config.Services {
		if service.Auth {
			fmt.Printf("Service '%s' requires authentication using method '%s'\n", service.Name, service.AuthMethod)
		}

		if service.Auth && service.AuthMethod == "" {
			fmt.Printf("Service '%s' requires authentication but no 'auth_method' specified\n", service.Name)
		}

		if service.Auth && service.AuthMethod == "api-key" {
			fmt.Printf("Service '%s' requires API key authentication\n", service.Name)
			fmt.Printf("Checking environment for api-key variable...\n")
			if ok, err := validateApiKeyAuth(); !ok {
				return false, err
			}
			return true, nil
		}

	}
	return true, nil
}

// Main Function
func main() {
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

	port := config.Port
	if port == "" {
		port = "8080"
	}

	if ok, err := initiateAuth(config); !ok {
		fmt.Println(err)
		return
	}
	initiateRoutes(config)
	fmt.Println("Server starting on port " + port)
	if err := http.ListenAndServe(":"+port, nil); err != nil {
		fmt.Println("Server error:", err)
		os.Exit(1)
	}
}
