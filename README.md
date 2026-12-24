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

## Project layout

| File | Contents |
|---|---|
| [main.go](main.go) | Configuration loading and validation, route registration, server startup |
| [proxy.go](proxy.go) | Forwarding, passthru and mapping modes |
| [auth.go](auth.go) | Authentication dispatch, API key, Basic and HMAC |
| [auth_token.go](auth_token.go) | JWT, OpenID Connect and OAuth 2.0 |
| [tls.go](tls.go) | HTTPS and mutual TLS |
| [env.example](env.example) | Environment variables for secrets |

## Limitations

- Restart the gateway after changing `config.yml` or an environment variable.
- There is one secret, or set of users, per authentication method. Services using the same method share it.
- There is no rate limiting, response caching or access logging.
- `Dockerfile` and `docker-compose.yml` are empty placeholders. Container deployment is not set up yet.

## Security notes

- Without the `tls` settings the gateway uses plain HTTP, so keys, passwords and tokens travel unencrypted. Use HTTPS, or a TLS-terminating proxy, for anything beyond your own machine.
- Do not commit secrets, certificates or private keys.
