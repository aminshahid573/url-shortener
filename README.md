# url-shortener

[![CI](https://github.com/aminshahid573/url-shortener/actions/workflows/ci.yml/badge.svg)](https://github.com/aminshahid573/url-shortener/actions/workflows/ci.yml)

A URL shortening service written in Go (1.26+), backed by PostgreSQL.

## Features

**Links**
- Random 7 character base62 codes from `crypto/rand`, or custom aliases
- Optional expiry; expired links return `410 Gone`
- Listing with keyset (cursor) pagination, so page 1,000 costs the same as page 1
- QR codes as PNG or compact SVG, with `ETag` support so clients can cache them
- Partial updates with `PATCH`, invalidating the cache on every change
- `Idempotency-Key` support on create endpoints: a retried request gets the original response instead of creating a duplicate, enforced across replicas through Redis
- Bulk creation of up to 100 links, processed concurrently with a per-item status; the batch is charged against the rate limit per item
- URL validation: http/https only, no embedded credentials, no private or loopback hosts, no links back to the service itself

**Storage and performance**
- PostgreSQL through pgx, with embedded migrations guarded by an advisory lock
- Redis read-through cache for redirects, with negative caching and request coalescing
- A circuit breaker on every Redis call: when Redis goes down, requests stop waiting on it within a few calls and fall back to PostgreSQL in under a millisecond, then recover on their own
- Click analytics recorded off the request path. With Redis, clicks travel through a Redis Stream with a consumer group shared by all replicas: they survive crashes and database outages, stalled batches are taken over by other replicas, and every click is counted exactly once
- Crawlers and link preview fetchers (Slack, WhatsApp, Facebook and so on) are filtered out, and clicks are broken down by device
- Rollup tables updated in the same statement as each insert, so stats for a link with millions of clicks are a handful of index lookups

**Security**
- API keys, stored only as SHA-256 hashes, with per-key link ownership
- Rate limiting on link creation, shared across replicas through Redis (GCRA in a Lua script)
- `X-Forwarded-For` is only trusted from configured proxies
- Security headers, request body limits, strict JSON decoding

**Operations**
- Prometheus metrics on a separate port: per-route rate and latency, cache hit ratio, pool usage, dropped clicks
- OpenTelemetry tracing across HTTP, PostgreSQL, Redis and the click pipeline, exported over OTLP; spans are named after routes and log lines carry the trace ID
- Structured JSON logs with request IDs
- Liveness and readiness probes
- Graceful shutdown that drains in-flight requests and flushes pending clicks

## Quick start

```sh
make up        # docker compose: app, PostgreSQL and Redis
```

```sh
curl -X POST localhost:8080/api/v1/links \
  -H 'Content-Type: application/json' \
  -d '{"url":"https://go.dev","alias":"golang"}'

curl -i localhost:8080/golang
curl localhost:8080/api/v1/links/golang/stats
```

Metrics are on `localhost:9090/metrics`. Stop everything with `make down`.

To see traces in Jaeger at `localhost:16686`:

```sh
TRACING_ENABLED=true docker compose --profile tracing up --build -d
```

## Project layout

```
api                   OpenAPI document
cmd/server            entry point and wiring
cmd/keyctl            API key management
internal/analytics    click recorder and statistics
internal/auth         API key issuing and verification
internal/clickstream  Redis Streams click pipeline
internal/cache        Redis cache for link lookups
internal/config       environment configuration
internal/httpapi      routes, handlers, middleware
internal/logx         request-scoped logging
internal/metrics      Prometheus metrics
internal/randx        random string generation
internal/ratelimit    in-memory and Redis rate limiters
internal/shortener    domain model, validation, link service
internal/storage      PostgreSQL and in-memory storage
internal/tracing      OpenTelemetry setup and Redis spans
deploy/k8s            Kustomize base and overlays
loadtest              k6 load and spike tests
```

## Kubernetes

Manifests live in `deploy/k8s` as a Kustomize base with two overlays:

- `overlays/dev` runs everything, including throwaway PostgreSQL and Redis, on a local cluster:

  ```sh
  kubectl apply -k deploy/k8s/overlays/dev
  kubectl -n url-shortener-dev port-forward svc/url-shortener 8080:80
  ```

- `overlays/production` expects managed PostgreSQL and Redis, with their URLs in a secret created outside of git (see the comment at the top of its `kustomization.yaml`). It adds TLS ingress, a `ServiceMonitor` and alerting rules.

What the base takes care of:

- Migrations run in an init container (`server migrate`); pods starting together queue on a PostgreSQL advisory lock
- Zero-downtime rollouts: `maxUnavailable: 0`, readiness on `/readyz`, and a `preStop` pause so load balancers stop routing to a pod before it drains
- Autoscaling on CPU from 3 to 20 replicas with a slow scale-down, a `PodDisruptionBudget`, and spreading across zones and nodes
- Restricted Pod Security: non-root, read-only root filesystem, all capabilities dropped, no service account token
- `GOMEMLIMIT` and `GOMAXPROCS` derived from the container limits
- A `NetworkPolicy` that only admits traffic from the ingress controller and Prometheus

CI renders both overlays and validates them with kubeconform, including the Prometheus Operator CRDs.

## Running without Docker

```sh
make run
```

Without `DATABASE_URL` everything is kept in memory, which is handy for quick experiments. Point it at real services to keep data:

```sh
DATABASE_URL=postgres://user:pass@localhost:5432/shortener?sslmode=disable \
REDIS_URL=redis://localhost:6379/0 \
make run
```

Migrations in `internal/storage/postgres/migrations` run on startup unless `DATABASE_AUTO_MIGRATE=false`. See `.env.example` for a starting point.

## Development

```sh
make test    # unit tests with the race detector
make lint    # golangci-lint
make cover   # coverage summary
make bench   # benchmarks
make fuzz    # run every fuzz target (FUZZTIME=30s each by default)
```

Fuzzing already caught two real bugs in URL validation: a URL could pass the length check and then grow past it once escaped, and an IPv6 address with a zone (`fe80::1%eth0`) slipped past the private address check. Failing inputs found by the fuzzer are kept in `testdata/fuzz` and run as regular tests.

Integration tests run when these are set, and are skipped otherwise:

```sh
TEST_DATABASE_URL=postgres://user:pass@localhost:5432/shortener_test?sslmode=disable \
TEST_REDIS_URL=redis://localhost:6379/15 \
make test
```

CI runs them against PostgreSQL and Redis service containers on the minimum supported Go version and on the latest stable release.

## Performance

Go benchmarks for the hot paths (`make bench`), measured on a 2-core cloud VM with in-memory storage and the full middleware stack (Go 1.24 build, before the upgrade to 1.26):

| Benchmark | Time per op | Allocations |
| --- | --- | --- |
| Redirect, end to end through the router | 7.7 µs | 39 |
| Create a link | 11.7 µs | 62 |
| Stats for a link with 10,000 clicks | 20 µs | 82 |
| Rate limiter decision (in memory) | 136 ns | 0 |
| Queue a click | 130 ns | 0 |
| Verify an API key | 172 ns | 1 |

For a real deployment, `loadtest/` has [k6](https://k6.io) scripts:

- `make load` runs redirects, creates and stats reads together at fixed arrival rates (1000, 50 and 10 per second by default) and fails if p95 redirect latency goes above 25 ms or more than 1% of requests fail
- `make spike` simulates a link going viral: one code jumps from 10 to 5000 requests per second

Both read `BASE_URL`, `API_KEY` and rate overrides such as `REDIRECT_RPS` from the environment. Raise `RATE_LIMIT_REQUESTS` on the target first, or the create scenario mostly measures `429`s.

## Supply chain

- Every push runs `govulncheck`, golangci-lint, fuzzing, the OpenAPI linter and Kubernetes schema validation, builds the image and scans it with Trivy
- Dependabot keeps Go modules, GitHub Actions and the base image up to date
- Pushing a `v*` tag builds release binaries with GoReleaser and a multi-arch (amd64, arm64) image on GHCR, cross-compiled rather than emulated. The image ships with an SBOM and build provenance, and is signed with Sigstore cosign using the workflow's identity, so anyone can verify where it came from:

```sh
cosign verify ghcr.io/aminshahid573/url-shortener:1.0.0 \
  --certificate-identity-regexp 'https://github.com/aminshahid573/url-shortener/' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

## Authentication

When `AUTH_ENABLED=true` (the default in production) every `/api/v1` request needs an API key. Keys are managed with `keyctl`, which talks to the same database:

```sh
docker compose run --rm --entrypoint /keyctl app create -name my-app
```

or without Docker:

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

The full contract is in [`api/openapi.yaml`](api/openapi.yaml) (OpenAPI 3.1), which the server also serves at `/api/v1/openapi.yaml`. A test fails if a route is added without documenting it, and CI lints the document.

| Method | Path | Description |
| --- | --- | --- |
| `POST` | `/api/v1/links` | Create a short link |
| `POST` | `/api/v1/links/batch` | Create up to 100 links in one request |
| `GET` | `/api/v1/links?limit=20&cursor=...` | List your links, newest first |
| `GET` | `/api/v1/links/{code}` | Get link details |
| `PATCH` | `/api/v1/links/{code}` | Change the URL or expiry (`"expires_at": null` removes it) |
| `DELETE` | `/api/v1/links/{code}` | Delete a link |
| `GET` | `/api/v1/links/{code}/stats?days=30` | Click statistics |
| `GET` | `/api/v1/links/{code}/qr?format=png&size=256` | QR code for the short URL (`png` or `svg`, 64 to 1024 px) |
| `GET` | `/{code}` | Redirect to the original URL |

```sh
curl -X POST localhost:8080/api/v1/links \
  -H 'Content-Type: application/json' \
  -d '{"url":"https://go.dev","alias":"golang","expires_at":"2027-01-01T00:00:00Z"}'
```

`alias` and `expires_at` are optional. Without an alias a random 7 character code is generated.

Both create endpoints accept an `Idempotency-Key` header. Retrying with the same key and body returns the stored response with `Idempotent-Replayed: true`; the same key with a different body is rejected with `422`, and a retry while the first request is still running gets `409`. Server errors are not stored, so they can be retried. Keys are kept for 24 hours and scoped to the API key that sent them.

```sh
curl -X POST localhost:8080/api/v1/links \
  -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: 6f1c2a9e-order-42' \
  -d '{"url":"https://go.dev"}'
```

A batch returns `200` with a result for every item, in order:

```json
{"created": 1, "failed": 1, "results": [
  {"index": 0, "status": 201, "link": {"code": "aB3xY9k", "...": "..."}},
  {"index": 1, "status": 409, "error": {"code": "alias_taken", "message": "alias is already in use"}}
]}
```

Errors share one shape:

```json
{"error": {"code": "validation_failed", "message": "must use http or https", "field": "url"}}
```

Redirects use `302 Found` with `Cache-Control: no-store`, so every visit is counted and deleted or expired links stop working right away.

`GET /healthz` is the liveness probe. `GET /readyz` also checks PostgreSQL and Redis and returns `503` if either is down.

## Design notes

- **302, not 301.** Browsers cache permanent redirects indefinitely, which would hide clicks from analytics and keep deleted links working.
- **Clicks never slow down redirects.** They go into a bounded buffer and leave in pipelined batches. If the buffer fills up, clicks are dropped and counted in `urlshort_clicks_dropped_total` instead of blocking requests.
- **At-least-once delivery, exactly-once counting.** The producer gives every click an event ID before it leaves the process. Consumers acknowledge stream entries only after they are stored, and entries left unacknowledged by a crashed replica are claimed by another one with `XAUTOCLAIM`. Redelivery is harmless because the clicks table has a unique index on the event ID and the rollups only count rows that were actually inserted. If Redis is down, the producer writes straight to PostgreSQL with the same IDs. Entries that cannot be decoded go to a dead-letter stream instead of blocking the group.
- **Redis is optional at runtime.** All Redis traffic goes through a circuit breaker installed as a go-redis hook. After five consecutive failures it opens and every Redis call fails instantly for five seconds, then a single trial call decides whether to close it. Server replies such as a missing key or `NOGROUP` do not count as failures, and the connection handshake bypasses the breaker so the trial can actually reconnect. Measured locally: with Redis killed, redirect latency goes from 0.4 s on the first request to under 3 ms once the breaker opens.
- **The cache fails open.** If Redis is down, lookups go straight to PostgreSQL. The one exception is deleting a link: if the cache entry cannot be removed the request fails, because a stale entry would keep redirecting.
- **The rate limiter fails open too.** An unavailable limiter backend lets requests through and logs a warning.
- **Rollups instead of scans.** Totals, daily counts, referrers and devices live in small aggregate tables that are upserted together with the raw clicks in one statement, so they cannot drift apart. Each upsert sorts its rows so concurrent writers lock them in the same order and never deadlock.
- **Preview fetchers are not people.** Pasting a link into Slack or WhatsApp triggers a fetch from their servers. Those requests still get the redirect but are counted in `urlshort_bot_clicks_total` instead of the link's stats.
- **Other people's links look missing.** Reading or deleting a link owned by another key returns `404`, not `403`, so keys cannot discover which codes exist.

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
| `RATE_LIMIT_REQUESTS` | `100` | Links that may be created per window (a batch counts each item) |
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
| `TRACING_ENABLED` | on if an OTLP endpoint is set | Export OpenTelemetry traces |
| `TRACING_SAMPLE_RATIO` | `0.1` | Share of new traces to sample; incoming sampled traces are always continued |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | | Standard OpenTelemetry exporter settings, e.g. `http://collector:4318` |
