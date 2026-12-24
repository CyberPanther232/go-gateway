# syntax=docker/dockerfile:1

# ---- build ----
FROM golang:1.27-alpine AS build

WORKDIR /src

# Download modules first so they stay cached when only sources change
COPY go.mod go.sum ./
RUN go mod download && go mod verify

COPY . .

# A fully static binary, so the runtime image needs no libc
ENV CGO_ENABLED=0
RUN go build -trimpath -ldflags="-s -w" -o /out/go-gateway .

# ---- runtime ----
# distroless/static has CA certificates (needed for OIDC and OAuth2
# introspection over HTTPS) and a nonroot user, and nothing else
FROM gcr.io/distroless/static-debian12:nonroot

# config.yml is read from the working directory, so mount it at /app/config.yml
WORKDIR /app

COPY --from=build /out/go-gateway /usr/local/bin/go-gateway

# The default port; override it with 'port' in config.yml and the published port
EXPOSE 8080

USER nonroot:nonroot

ENTRYPOINT ["/usr/local/bin/go-gateway"]
