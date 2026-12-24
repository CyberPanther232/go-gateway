# Authentication

Each service sets `auth: true` and one `auth_method`. The gateway loads secrets and keys at startup and refuses to start if something is missing.

| `auth_method` | Client sends | Gateway needs | Removed before forwarding |
|---|---|---|---|
| [`api-key`](#api-key) | `X-API-Key` | `API_KEY` | `X-API-Key` |
| [`basic`](#basic) | `Authorization: Basic` | `BASIC_AUTH_USERS` | `Authorization` |
| [`hmac`](#hmac) | `X-Hub-Signature-256` | `HMAC_SECRET` | `X-Hub-Signature-256` |
| [`jwt`](#jwt) | `Authorization: Bearer` | `JWT_SECRET` or a public key | `Authorization` |
| [`oidc`](#openid-connect) | `Authorization: Bearer` | Provider URL and audience | `Authorization` |
| [`oauth2`](#oauth-20) | `Authorization: Bearer` | Introspection URL and client credentials | `Authorization` |
| [`mtls`](#mutual-tls) | Client certificate | CA and server certificates | Nothing |

The `curl.exe` examples assume a path named `/example` and, except for mTLS, plain HTTP on port 8080. Use HTTPS outside your own machine.

## API key

```yaml
auth_method: api-key
```

```powershell
$env:API_KEY = "choose-a-long-random-value"
go run .
```

```powershell
curl.exe -H "X-API-Key: choose-a-long-random-value" http://localhost:8080/example
```

## Basic

```yaml
auth_method: basic
```

Users are `name:bcrypt-hash` pairs separated by commas. Create a hash for each password:

```powershell
go run . hash-password
```

Use single quotes when setting the variable, because hashes contain `$`:

```powershell
$env:BASIC_AUTH_USERS = 'alice:<hash>,bob:<hash>'
go run .
```

`curl.exe` prompts for the password:

```powershell
curl.exe -u alice http://localhost:8080/example
```

## HMAC

For webhooks. The client signs the request body with a shared secret, in the same format GitHub uses: `sha256=<hex HMAC-SHA256>`.

```yaml
auth_method: hmac
```

```powershell
$env:HMAC_SECRET = "choose-a-long-random-value"
go run .
```

To sign a test request in PowerShell 7, for a path that allows `POST`:

```powershell
$body = '{"event":"test"}'
$key = [Text.Encoding]::UTF8.GetBytes("choose-a-long-random-value")
$hmac = [Security.Cryptography.HMACSHA256]::new($key)
$digest = $hmac.ComputeHash([Text.Encoding]::UTF8.GetBytes($body))
$signature = "sha256=" + [Convert]::ToHexString($digest).ToLower()

Invoke-RestMethod http://localhost:8080/example -Method Post `
  -Headers @{ "X-Hub-Signature-256" = $signature } `
  -ContentType "application/json" -Body $body
```

Limits:

- Only the body is signed. A captured request can be sent again, including to another path or method in an `hmac` service.
- Empty bodies are rejected, so `GET` requests do not work.
- Bodies over 10 MB are rejected.

## JWT

The gateway verifies tokens itself. Tokens must have an `exp` claim. It does not issue tokens.

```yaml
auth_method: jwt
jwt:
  issuer: https://auth.example.com     # recommended
  audience: go-gateway                 # recommended
  public_key_file: ./jwt-public.pem    # omit to use JWT_SECRET
```

Set `issuer` and `audience`. Without them, any unexpired token signed with your key is accepted.

| Key source | Accepted algorithms |
|---|---|
| `JWT_SECRET` (at least 32 characters) | HS256, HS384, HS512 |
| RSA public key | RS256, RS384, RS512, PS256, PS384, PS512 |
| ECDSA public key | ES256, ES384, ES512 |
| Ed25519 public key | EdDSA |

```powershell
curl.exe -H "Authorization: Bearer <token>" http://localhost:8080/example
```

## OpenID Connect

For tokens issued by an identity provider. The gateway finds the provider's public keys through discovery and checks the signature, issuer, audience and expiry. It does not handle browser login: clients must already have a token.

```yaml
auth_method: oidc
oidc:
  issuer: https://accounts.example.com   # must match the token's "iss" exactly
  audience: my-client-id                 # must appear in the token's "aud"
```

The provider must be reachable when the gateway starts. Call it as for [JWT](#jwt).

## OAuth 2.0

The gateway asks your authorization server about each token using [token introspection (RFC 7662)](https://www.rfc-editor.org/rfc/rfc7662). This works with opaque tokens.

```yaml
auth_method: oauth2
oauth2:
  introspection_url: https://auth.example.com/oauth2/introspect
  required_scopes: [read]              # optional, all are required
```

The gateway authenticates to that endpoint with its own client credentials:

```powershell
$env:OAUTH2_CLIENT_ID = "go-gateway"
$env:OAUTH2_CLIENT_SECRET = "the-client-secret"
go run .
```

| Result | Status |
|---|---|
| Token is active and has the scopes | Request is forwarded |
| Token is not active | `401` |
| A required scope is missing | `403` |
| Introspection fails | `502` |

Results are not cached, so every request calls the authorization server. Call the gateway as for [JWT](#jwt).

## Mutual TLS

The client proves its identity with a certificate signed by your CA.

```yaml
tls:
  cert_file: ./server.pem
  key_file: ./server.key
  client_ca_file: ./ca.pem

services:
  - name: partner-service
    auth: true
    auth_method: mtls
    mtls:
      allowed_names: [partner]   # optional
    mode: mapping
    api_endpoint_url: http://localhost:11434
    routes:
      - name: partner-routes
        paths:
          - name: /example
            target: /api/version
```

`allowed_names` is compared with the certificate's common name and DNS names. Without it, any certificate signed by the CA is accepted.

`tls` applies to the whole port, so every service is then served over HTTPS. Client certificates are only required by `mtls` services.

### Test certificates

These OpenSSL 3 commands create a throwaway CA, server certificate and client certificate for local testing. Do not use them in production. On Windows, Git includes OpenSSL.

```powershell
$openssl = "C:\Program Files\Git\usr\bin\openssl.exe"

# Certificate authority
& $openssl req -x509 -newkey rsa:2048 -nodes -days 30 -keyout ca.key -out ca.pem -subj "/CN=test-ca"

# Server certificate for localhost
& $openssl req -x509 -newkey rsa:2048 -nodes -days 30 -keyout server.key -out server.pem -subj "/CN=localhost" -CA ca.pem -CAkey ca.key -addext "subjectAltName=DNS:localhost" -addext "basicConstraints=CA:FALSE"

# Client certificate named "partner"
& $openssl req -x509 -newkey rsa:2048 -nodes -days 30 -keyout client.key -out client.pem -subj "/CN=partner" -CA ca.pem -CAkey ca.key -addext "basicConstraints=CA:FALSE" -addext "extendedKeyUsage=clientAuth"

# Bundle for calling from PowerShell
& $openssl pkcs12 -export -in client.pem -inkey client.key -out client.pfx -passout pass:test
```

Call the gateway from PowerShell 7.5 or later:

```powershell
$cert = [Security.Cryptography.X509Certificates.X509CertificateLoader]::LoadPkcs12FromFile("$PWD\client.pfx", "test")
Invoke-RestMethod https://localhost:8080/example -Certificate $cert -SkipCertificateCheck
```

`-SkipCertificateCheck` stops PowerShell rejecting the untrusted test server certificate. Use it only for local testing. The built-in Windows `curl.exe` may fail to use a client certificate from a file, with a `schannel` error.

On Linux or macOS:

```bash
curl --cacert ca.pem --cert client.pem --key client.key https://localhost:8080/example
```
