# url-shortener

[![CI](https://github.com/aminshahid573/url-shortener/actions/workflows/ci.yml/badge.svg)](https://github.com/aminshahid573/url-shortener/actions/workflows/ci.yml)

A URL shortening service written in Go, backed by PostgreSQL.

## Features

- Random base62 codes from `crypto/rand`, or custom aliases
- Optional link expiry (`410 Gone` once expired)
- URL validation: http/https only, no embedded credentials, no private or loopback hosts, no links back to the service itself
- Click analytics recorded off the request path in batches, with daily counts and top referrers
- Per-IP rate limiting on link creation, with `RateLimit-*` and `Retry-After` headers. With Redis configured the limit is shared across replicas (GCRA in a Lua script), otherwise an in-process token bucket is used
- `X-Forwarded-For` is only trusted from configured proxies
- API keys (only a SHA-256 hash is stored) with per-key link ownership; redirects stay public
- Prometheus metrics on a separate port: request rate and latency per route, cache hit ratio, connection pool usage, dropped clicks
- Structured JSON logs with request IDs, panic recovery, security headers
- PostgreSQL storage through pgx, with embedded migrations guarded by an advisory lock
- Optional Redis read-through cache for redirects, with negative caching and request coalescing
- Graceful shutdown that drains in-flight requests and flushes pending clicks

## Project layout

```
cmd/server            entry point and wiring
cmd/keyctl            API key management
internal/auth         API key issuing and verification
internal/cache        Redis cache for link lookups
internal/config       environment configuration
internal/shortener    domain model, validation, link service
internal/analytics    click recorder and statistics
internal/ratelimit    token bucket limiter
internal/httpapi      routes, handlers, middleware
internal/logx         request-scoped logging
internal/metrics      Prometheus metrics
internal/storage      storage implementations
```

## Running locally

```sh
make run
```

The server listens on `:8080` by default. Without `DATABASE_URL` it keeps everything in memory, which is handy for quick experiments.

To use PostgreSQL:

```sh
DATABASE_URL=postgres://user:pass@localhost:5432/shortener?sslmode=disable make run
```

Migrations in `internal/storage/postgres/migrations` run on startup unless `DATABASE_AUTO_MIGRATE=false`.

With Docker:

```sh
docker build -t url-shortener .
docker run --rm -p 8080:8080 url-shortener
```

## Development

```sh
make test    # tests with the race detector
TEST_DATABASE_URL=postgres://... TEST_REDIS_URL=redis://localhost:6379/0 make test   # include integration tests
make lint    # golangci-lint
make cover   # coverage summary
```

## Authentication

When `AUTH_ENABLED=true` (the default in production) every `/api/v1` request needs an API key. Keys are managed with `keyctl`, which talks to the same database:

```sh
DATABASE_URL=postgres://... go run ./cmd/keyctl create -name my-app
DATABASE_URL=postgres://... go run ./cmd/keyctl list
DATABASE_URL=postgres://... go run ./cmd/keyctl revoke -id <id>
```

Send the key as a bearer token:

```sh
curl -H "Authorization: Bearer usk_..." localhost:8080/api/v1/links/golang
```

A key can only read, delete and view stats for the links it created. Requests for someone else's link get `404`. Rate limits apply per key for authenticated requests and per IP otherwise.

## API

| Method | Path | Description |
| --- | --- | --- |
| `POST` | `/api/v1/links` | Create a short link |
| `GET` | `/api/v1/links/{code}` | Get link details |
| `DELETE` | `/api/v1/links/{code}` | Delete a link |
| `GET` | `/api/v1/links/{code}/stats?days=30` | Click statistics |
| `GET` | `/{code}` | Redirect to the original URL |

```sh
curl -X POST localhost:8080/api/v1/links \
  -H 'Content-Type: application/json' \
  -d '{"url":"https://go.dev","alias":"golang","expires_at":"2027-01-01T00:00:00Z"}'
```

`alias` and `expires_at` are optional. Without an alias a random 7 character code is generated.

Errors share one shape:

```json
{"error": {"code": "validation_failed", "message": "must use http or https", "field": "url"}}
```

Redirects use `302 Found` with `Cache-Control: no-store`, so every visit is counted and deleted or expired links stop working right away.

`GET /healthz` and `GET /readyz` are available for liveness and readiness probes.

## Configuration

| Variable | Default | Description |
| --- | --- | --- |
| `APP_ENV` | `development` | `development` or `production` |
| `BASE_URL` | `http://localhost:8080` | Public URL used to build short links |
| `HTTP_ADDR` | `:8080` | Listen address |
| `HTTP_READ_TIMEOUT` | `5s` | |
| `HTTP_READ_HEADER_TIMEOUT` | `2s` | |
| `HTTP_WRITE_TIMEOUT` | `10s` | |
| `HTTP_IDLE_TIMEOUT` | `60s` | |
| `HTTP_SHUTDOWN_TIMEOUT` | `15s` | Time allowed for in-flight requests on shutdown |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| `LOG_FORMAT` | `json` | `json` or `text` |
| `RATE_LIMIT_ENABLED` | `true` | Limit link creation per client IP |
| `RATE_LIMIT_REQUESTS` | `30` | Requests allowed per window |
| `RATE_LIMIT_WINDOW` | `1m` | Window over which the quota refills |
| `TRUSTED_PROXIES` | | Comma separated CIDRs or IPs whose `X-Forwarded-For` is trusted |
| `ANALYTICS_BUFFER_SIZE` | `10000` | Clicks held in memory before new ones are dropped |
| `ANALYTICS_BATCH_SIZE` | `500` | Clicks written per batch |
| `ANALYTICS_FLUSH_INTERVAL` | `2s` | Maximum time a click waits before being written |
| `DATABASE_URL` | | PostgreSQL connection string, required when `APP_ENV=production` |
| `DATABASE_MAX_CONNS` | `10` | Connection pool size |
| `DATABASE_AUTO_MIGRATE` | `true` | Apply migrations on startup |
| `REDIS_URL` | | Enables the Redis cache, e.g. `redis://localhost:6379/0` |
| `CACHE_TTL` | `1h` | How long a link stays cached (capped at its expiry) |
| `CACHE_NEGATIVE_TTL` | `30s` | How long unknown codes are cached as missing |
| `AUTH_ENABLED` | `true` in production | Require API keys on `/api/v1` routes |
| `METRICS_ADDR` | `:9090` | Prometheus `/metrics` listener; set empty to disable |
