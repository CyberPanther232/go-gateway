# go-gateway

A small API gateway written in Go. It authenticates each request and forwards it to an upstream API. It is configured with a single YAML file, loosely based on Kong's declarative format.

```
client ──► go-gateway (authenticate, route) ──► upstream API
```

## Features

- **Seven authentication methods:** API key, Basic, HMAC signature, JWT, OpenID Connect, OAuth 2.0 introspection and mutual TLS. Each service picks one.
- **Passthru mode:** forwards requests with the same path and query.
- **Mapping mode:** sends chosen paths to a different path or server.
- **Method filtering:** each path can be limited to certain HTTP methods.
- **HTTPS:** optional, with client certificate verification.
- **Health endpoint:** an unauthenticated `GET /healthz` for load balancers and container health checks.

## Requirements

- Go 1.27.5 or later (see [go.mod](go.mod))
- An upstream API to forward to. The examples use [Ollama](https://ollama.com) on `localhost:11434`.

## Quick start

The commands below are PowerShell. Run them from the project folder, because `config.yml` is read from the current directory.

1. Create `config.yml`:

   ```yaml
   services:
     - name: ollama
       auth: true
       auth_method: api-key
       mode: passthru
       api_endpoint_url: http://localhost:11434
       routes:
         - name: ollama-routes
           paths:
             - name: /api/tags
               methods: [GET]
             - name: /api/chat
               methods: [POST]
   ```

2. Set the API key and start the gateway:

   ```powershell
   $env:API_KEY = "choose-a-long-random-value"
   go run .
   ```

   In bash, use `export API_KEY="choose-a-long-random-value"`.

3. In a second terminal, send a request with the same key:

   ```powershell
   curl.exe -H "X-API-Key: choose-a-long-random-value" http://localhost:8080/api/tags
   ```

   To send a chat message, replace `gemma4` with a model you have installed:

   ```powershell
   $body = @{
     model    = "gemma4"
     stream   = $false
     messages = @(@{ role = "user"; content = "Hello" })
   } | ConvertTo-Json -Depth 3

   Invoke-RestMethod http://localhost:8080/api/chat -Method Post `
     -Headers @{ "X-API-Key" = "choose-a-long-random-value" } `
     -ContentType "application/json" -Body $body
   ```

[config.yml.example](config.yml.example) has a longer example that also shows mapping mode.

## Documentation

- [Configuration](docs/configuration.md): every setting, routing rules, passthru and mapping modes, and troubleshooting
- [Authentication](docs/authentication.md): how to set up and call each authentication method

## Build and test

```powershell
go build -o go-gateway.exe .
go test ./...
go vet ./...
```

On Linux or macOS, build with `go build -o go-gateway .`

## Docker

The image is built in two stages: the binary is compiled with CGO disabled, then
copied into `gcr.io/distroless/static-debian12:nonroot`. The result is about
11 MB, runs as a non-root user and contains no shell or package manager. It does
include CA certificates, which OpenID Connect and OAuth 2.0 introspection need.

`config.yml` is read from the working directory, so mount it at `/app/config.yml`,
along with anything it points at (`tls.cert_file`, `tls.key_file`,
`tls.client_ca_file`, `jwt.public_key_file`).

Put the secrets from [env.example](env.example) in a `.env` file next to
[docker-compose.yml](docker-compose.yml), then:

```powershell
docker compose up -d --build
```

The gateway exits if a secret for a configured `auth_method` is missing, so set
`API_KEY` (or the variable your method needs) before starting.

`localhost` inside the container is the container itself, so an
`api_endpoint_url` of `http://localhost:11434` will not reach a server on your
machine. Use `http://host.docker.internal:11434`, or the service name of another
container in the same compose project.

### Health checks

The image declares a `HEALTHCHECK` that runs `go-gateway healthcheck`. Because a
distroless image has no `curl` or `wget`, the binary probes its own `/healthz`
over loopback, reading the port and TLS settings from `config.yml`. Other compose
services can wait for it with `condition: service_healthy`.

If `config.yml` defines a `/healthz` path of its own, that route wins and the
built-in endpoint is disabled, which the gateway reports at startup. The
container health check then fails, because the configured route requires
authentication. Choose a different path, or drop the `HEALTHCHECK`.

### Basic authentication hashes

Allocate a terminal so the password prompt can read from it:

```powershell
docker run -it --rm go-gateway hash-password
```

## Project layout

| File | Contents |
|---|---|
| [main.go](main.go) | Configuration loading and validation, route registration, server startup |
| [proxy.go](proxy.go) | Forwarding, passthru and mapping modes |
| [auth.go](auth.go) | Authentication dispatch, API key, Basic and HMAC |
| [auth_token.go](auth_token.go) | JWT, OpenID Connect and OAuth 2.0 |
| [tls.go](tls.go) | HTTPS and mutual TLS |
| [health.go](health.go) | The `/healthz` endpoint and the `healthcheck` command |
| [Dockerfile](Dockerfile) | Container image, built in two stages |
| [env.example](env.example) | Environment variables for secrets |

## Limitations

- Restart the gateway after changing `config.yml` or an environment variable.
- There is one secret, or set of users, per authentication method. Services using the same method share it.
- There is no rate limiting, response caching or access logging.
- `/healthz` reports only that the gateway is listening. It does not check the upstream APIs.

## Security notes

- Without the `tls` settings the gateway uses plain HTTP, so keys, passwords and tokens travel unencrypted. Use HTTPS, or a TLS-terminating proxy, for anything beyond your own machine.
- Do not commit secrets, certificates or private keys.
