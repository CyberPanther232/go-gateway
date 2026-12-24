# Configuration

The gateway reads `config.yml` from the current working directory at startup. Relative file paths inside it, such as certificates, are resolved from the same directory. Secrets go in environment variables, not in this file. The app does not load `.env` files.

> **Check your spelling.** Unknown keys are ignored without a warning. For example, a misspelled `required_scopes` or `allowed_names` leaves that restriction switched off.

## Structure

```yaml
port: "8080"

tls:                          # optional
  cert_file: ./server.pem
  key_file: ./server.key
  client_ca_file: ./ca.pem    # only for mtls

services:
  - name: example-service
    auth: true
    auth_method: api-key
    mode: mapping
    api_endpoint_url: http://localhost:11434
    routes:
      - name: example-routes
        paths:
          - name: /models
            methods: [GET]
            target: /api/tags
```

## Top level

| Key | Required | Description |
|---|---|---|
| `port` | No | Port to listen on. Default `8080`. |
| `tls.cert_file` | With `tls` | Server certificate (PEM). Setting it turns on HTTPS for the whole port. |
| `tls.key_file` | With `tls` | Server private key (PEM). |
| `tls.client_ca_file` | For `mtls` | CA certificate that client certificates must be signed by. |
| `services` | Yes | At least one service. |

## Services

| Key | Required | Description |
|---|---|---|
| `name` | Yes | Used in logs and error messages. |
| `auth` | Yes | Must be `true`. |
| `auth_method` | Yes | `api-key`, `basic`, `hmac`, `jwt`, `oidc`, `oauth2` or `mtls`. See [Authentication](authentication.md). |
| `api_endpoint_url` | Yes | Upstream base URL, starting with `http://` or `https://`. |
| `mode` | No | `passthru` (default) or `mapping`. |
| `routes` | Yes | At least one route. |
| `jwt`, `oidc`, `oauth2`, `mtls` | Varies | Settings for that authentication method. |

## Routes and paths

A route is a named group of paths.

| Key | Required | Description |
|---|---|---|
| `routes[].name` | Yes | Name of the group. |
| `routes[].paths` | Yes | At least one path. |
| `paths[].name` | Yes | Path to expose, starting with `/`. |
| `paths[].methods` | No | Allowed HTTP methods, such as `[GET, POST]`. All are allowed if omitted. |
| `paths[].target` | No | Where to forward instead. Mapping mode only. |

### Matching rules

Paths follow the pattern rules of Go's [`http.ServeMux`](https://pkg.go.dev/net/http#ServeMux).

| `name` | Matches |
|---|---|
| `/status` | Only `/status` |
| `/files/` | `/files/` and everything below it. `/files` is redirected to `/files/`. |
| `/users/{id}` | One segment in place of `{id}`, such as `/users/42` |
| `/` | Every path not matched by something else |

- A method that is not listed returns `405`. Allowing `GET` also allows `HEAD`.
- All services share one port, so paths must be unique across services. Conflicting paths stop the gateway at startup.
- Only listed paths are reachable. Anything else returns `404`.

## Passthru mode

The request path and query are appended to `api_endpoint_url`.

| `api_endpoint_url` | Request | Forwarded to |
|---|---|---|
| `http://localhost:11434` | `/api/chat` | `http://localhost:11434/api/chat` |
| `http://localhost:11434/api` | `/chat` | `http://localhost:11434/api/chat` |

If the URL already ends in `/api`, do not repeat `/api` in `paths[].name`.

## Mapping mode

A path with a `target` is forwarded there. A path without one behaves as in passthru mode. The target can be:

- **A path** starting with `/`, which is appended to `api_endpoint_url`, including any path that URL already has
- **A full URL**, which replaces `api_endpoint_url` for that path

With `api_endpoint_url: http://localhost:11434`:

| `name` | `target` | Request | Forwarded to |
|---|---|---|---|
| `/models` | `/api/tags` | `/models` | `http://localhost:11434/api/tags` |
| `/openai/` | `/v1/` | `/openai/models` | `http://localhost:11434/v1/models` |
| `/status` | `http://localhost:9000/health` | `/status` | `http://localhost:9000/health` |

- If `name` ends in `/`, whatever follows it is appended to the target.
- Query parameters are kept, after any that the target already has.
- Wildcards such as `{id}` are not supported in `target`.

## What the upstream receives

- The method, body and query of the original request
- The upstream's own host name in the `Host` header
- `X-Forwarded-For`, `X-Forwarded-Host` and `X-Forwarded-Proto`
- Not the credential the gateway checked (see [Authentication](authentication.md)). `X-API-Key` is always removed, whatever the method.

## Responses from the gateway

| Status | Meaning |
|---|---|
| `400` | The path contains a `..` segment |
| `401` | Missing or invalid credentials |
| `403` | Valid credentials, but a required scope or allowed certificate name is missing |
| `404` | No path matches |
| `405` | The method is not allowed for this path |
| `413` | An `hmac` request body is larger than 10 MB |
| `502` | The upstream or the OAuth 2.0 server could not be reached |

Other statuses come from the upstream.

## Troubleshooting

| Symptom | Likely cause |
|---|---|
| `AUTH ERROR` at startup | A secret is not set in the terminal that runs the gateway, or a key file or OIDC provider cannot be read |
| `SYNTAX ERROR` at startup | A required setting is missing or invalid. The message names it. |
| `404` | The path is not listed, or `/api` is missing or doubled |
| `401` | Wrong header, or the client's secret differs from the gateway's |
| `405` | The path's `methods` does not include the one you used. For example, Ollama's `/api/chat` needs `POST`. |
| Ollama replies with empty content and `"done_reason":"load"` | The body has no `messages`. Check that it is not spelled `message`. |
| No output for a long time | With `"stream": false`, nothing is returned until the whole answer is ready. The first request also loads the model. |

For `jwt`, `oidc` and `oauth2`, the gateway logs why a token was rejected.
