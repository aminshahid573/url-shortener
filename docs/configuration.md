# Configuration

Everything is an environment variable. The server checks them all at startup
and lists every mistake before it exits. Durations look like `500ms`, `30s`,
`5m`, `1h`.

## General

| Variable | Default | |
| --- | --- | --- |
| `APP_ENV` | `development` | `production` turns on API keys and makes `DATABASE_URL` required |
| `BASE_URL` | `http://localhost:8080` | public address, used to build short URLs |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error` |
| `LOG_FORMAT` | `json` | `json` or `text` |

## HTTP

| Variable | Default | |
| --- | --- | --- |
| `HTTP_ADDR` | `:8080` | where the API listens |
| `HTTP_READ_TIMEOUT` | `5s` | time to read a request |
| `HTTP_READ_HEADER_TIMEOUT` | `2s` | time to read the headers |
| `HTTP_WRITE_TIMEOUT` | `10s` | time to write a response |
| `HTTP_IDLE_TIMEOUT` | `60s` | how long idle connections stay open |
| `HTTP_SHUTDOWN_TIMEOUT` | `15s` | how long to let requests finish on shutdown |
| `TRUSTED_PROXIES` | | IPs or CIDRs of your load balancer, comma separated. Only these may set `X-Forwarded-For`. |

## PostgreSQL

| Variable | Default | |
| --- | --- | --- |
| `DATABASE_URL` | | e.g. `postgres://user:pass@host:5432/db?sslmode=require`. Without it, data stays in memory. |
| `DATABASE_MAX_CONNS` | `10` | connections per server |
| `DATABASE_AUTO_MIGRATE` | `true` | run migrations on startup; turn off if you run `server migrate` yourself |
| `CLICK_RETENTION_MONTHS` | `0` | months of raw clicks to keep before the current one; `0` keeps them all. Stats aren't affected. |

## Redis

Optional. Without it, the cache, rate limits and idempotency keys are per
server, and clicks are buffered in memory.

| Variable | Default | |
| --- | --- | --- |
| `REDIS_URL` | | e.g. `redis://localhost:6379/0`, or `rediss://` for TLS |
| `CACHE_TTL` | `1h` | how long a link stays cached |
| `CACHE_NEGATIVE_TTL` | `30s` | how long an unknown code stays cached as unknown |

go-redis options such as `?dial_timeout=2s` can go in the URL. By default the
timeouts are short (1s to connect, 500ms to read or write).

## API keys and rate limits

| Variable | Default | |
| --- | --- | --- |
| `AUTH_ENABLED` | on in production | require an API key on `/api/v1`; needs PostgreSQL |
| `RATE_LIMIT_ENABLED` | `true` | limit how fast links can be created |
| `RATE_LIMIT_REQUESTS` | `100` | links per window, per key or IP |
| `RATE_LIMIT_WINDOW` | `1m` | time for the quota to refill |

## Admin panel

Needs PostgreSQL. Don't expose it to the internet.

| Variable | Default | |
| --- | --- | --- |
| `ADMIN_ADDR` | `:8081` | where the panel listens; empty turns it off |
| `ADMIN_SECURE_COOKIE` | on in production | mark the session cookie `Secure`; keep it on behind HTTPS |

## Click tracking

| Variable | Default | |
| --- | --- | --- |
| `UNIQUE_VISITORS` | `true` | count unique visitors and keep visitors on one variant of a split link |
| `ANALYTICS_BUFFER_SIZE` | `10000` | clicks held in memory before new ones are dropped |
| `ANALYTICS_BATCH_SIZE` | `500` | clicks per database write |
| `ANALYTICS_FLUSH_INTERVAL` | `2s` | longest a click waits to be written (without Redis) |

## Metrics and tracing

| Variable | Default | |
| --- | --- | --- |
| `METRICS_ADDR` | `:9090` | Prometheus `/metrics`; empty turns it off |
| `TRACING_ENABLED` | on if an endpoint is set | send OpenTelemetry traces |
| `TRACING_SAMPLE_RATIO` | `0.1` | share of new traces to keep |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | | e.g. `http://otel-collector:4318` |

Other `OTEL_*` variables work as usual.

## Before going to production

- `APP_ENV=production` and the real `BASE_URL`
- `DATABASE_URL` and `REDIS_URL` with TLS
- `TRUSTED_PROXIES` set to your load balancer
- an API key (`keyctl create`) and an admin account (`keyctl admin create`)
- `ADMIN_ADDR` reachable only from your own network
- something scraping `METRICS_ADDR`
