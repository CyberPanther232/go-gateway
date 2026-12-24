package main

import (
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"strings"
)

const (
	modePassthru = "passthru"
	modeMapping  = "mapping"
)

// validateProxyConfig checks the settings that decide where requests are forwarded
func validateProxyConfig(service Service) error {
	mode := service.mode()
	if mode != modePassthru && mode != modeMapping {
		return &Error{message: fmt.Sprintf("SYNTAX ERROR: Service '%s' has unsupported 'mode' '%s' (supported: passthru, mapping)", service.Name, service.Mode)}
	}
	if !isHTTPURL(service.APIEndpointURL) {
		return &Error{message: fmt.Sprintf("SYNTAX ERROR: Service '%s' must have an 'api_endpoint_url' starting with http:// or https://", service.Name)}
	}

	for _, route := range service.Routes {
		for _, path := range route.Paths {
			if path.Target == "" {
				continue
			}
			if mode != modeMapping {
				return &Error{message: fmt.Sprintf("SYNTAX ERROR: Path '%s' has a 'target', which requires 'mode: mapping'", path.Name)}
			}
			if !strings.HasPrefix(path.Target, "/") && !isHTTPURL(path.Target) {
				return &Error{message: fmt.Sprintf("SYNTAX ERROR: Path '%s' has a 'target' that is neither a path starting with '/' nor an http(s) URL", path.Name)}
			}
			if strings.ContainsAny(path.Target, "{}") {
				return &Error{message: fmt.Sprintf("SYNTAX ERROR: Path '%s' has wildcards in 'target', which are not supported", path.Name)}
			}
		}
	}
	return nil
}

func isHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// newProxyHandler forwards requests matching path to the service's upstream
func newProxyHandler(service Service, path Path) http.HandlerFunc {
	// Both URLs have already been checked by validateProxyConfig
	base := parseUpstream(service.APIEndpointURL)
	var target *url.URL
	if path.Target != "" {
		target = parseUpstream(path.Target)
	}

	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL = upstreamURL(base, target, path.Name, pr.Out.URL)
			pr.Out.Host = ""
			// The gateway's key must not reach the upstream
			pr.Out.Header.Del(apiKeyHeader)
			pr.SetXForwarded()
		},
	}

	return func(w http.ResponseWriter, r *http.Request) {
		// Encoded "../" could let the upstream resolve to a path that was never exposed
		if slices.Contains(strings.Split(r.URL.Path, "/"), "..") {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		proxy.ServeHTTP(w, r)
	}
}

func parseUpstream(raw string) *url.URL {
	u, _ := url.Parse(raw)
	// JoinPath drops the leading "/" when the URL has no path
	if u.Path == "" {
		u.Path = "/"
	}
	return u
}

// upstreamURL builds the destination for a request that matched pattern.
// A nil target keeps the request path.
func upstreamURL(base, target *url.URL, pattern string, in *url.URL) *url.URL {
	dest, tail := *base, in.EscapedPath()

	if target != nil {
		// The target replaces the matched path. Anything below a trailing "/" is kept.
		tail = ""
		segments := strings.Count(pattern, "/")
		if parts := strings.SplitN(in.EscapedPath(), "/", segments+1); strings.HasSuffix(pattern, "/") && len(parts) > segments {
			tail = parts[segments]
		}

		if target.IsAbs() {
			dest = *target
		} else {
			dest = *base.JoinPath(target.EscapedPath())
			dest.RawQuery = joinQuery(base.RawQuery, target.RawQuery)
		}
	}

	out := &dest
	if tail != "" {
		out = dest.JoinPath(tail)
	}
	out.RawQuery = joinQuery(dest.RawQuery, in.RawQuery)
	return out
}

func joinQuery(a, b string) string {
	if a == "" || b == "" {
		return a + b
	}
	return a + "&" + b
}
