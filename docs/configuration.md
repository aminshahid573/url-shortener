# Configuration

Everything is set with environment variables. The server checks them all at
startup and refuses to start if any are wrong, listing every problem at once.

`.env.example` has a starting point for local development.

Durations use Go syntax: `500ms`, `30s`, `5m`, `1h`.

## General

| Variable | Default | Description |
| --- | --- | --- |
| `APP_ENV` | `development` | Set to `production` in production. This turns on authentication by default and makes `DATABASE_URL` required. |
| `BASE_URL` | `http://localhost:8080` | Public address of the service. Used to build short URLs and to stop people from shortening links to the shortener itself. |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error` |
| `LOG_FORMAT` | `json` | `json` or `text` |

## HTTP server

| Variable | Default | Description |
| --- | --- | --- |
| `HTTP_ADDR` | `:8080` | Address to listen on |
| `HTTP_READ_TIMEOUT` | `5s` | Time allowed to read a whole request |
| `HTTP_READ_HEADER_TIMEOUT` | `2s` | Time allowed to read request headers |
| `HTTP_WRITE_TIMEOUT` | `10s` | Time allowed to write a response |
| `HTTP_IDLE_TIMEOUT` | `60s` | How long idle keep-alive connections stay open |
| `HTTP_SHUTDOWN_TIMEOUT` | `15s` | On shutdown, how long to wait for running requests to finish |
| `TRUSTED_PROXIES` | | Comma separated IPs or CIDRs of your load balancer, e.g. `10.0.0.0/8`. Only these may set `X-Forwarded-For`. Leave empty if clients connect directly. |

## PostgreSQL

| Variable | Default | Description |
| --- | --- | --- |
| `DATABASE_URL` | | Connection string, e.g. `postgres://user:pass@host:5432/db?sslmode=require`. Without it, data is kept in memory. |
| `DATABASE_MAX_CONNS` | `10` | Connection pool size per instance (1 to 1000) |
| `DATABASE_AUTO_MIGRATE` | `true` | Apply migrations on startup. Turn off if you run `server migrate` separately. |
| `CLICK_RETENTION_MONTHS` | `0` | Whole months of raw clicks to keep before the current one; older monthly partitions are dropped. `0` keeps everything. Stats are not affected, they live in separate tables. |

## Redis

Redis is optional. Without it, caching, rate limits and idempotency keys work
per instance only, and clicks are buffered in memory.

| Variable | Default | Description |
| --- | --- | --- |
| `REDIS_URL` | | e.g. `redis://localhost:6379/0`, or `rediss://` for TLS |
| `CACHE_TTL` | `1h` | How long a link stays in the cache. Never longer than the link's expiry. |
| `CACHE_NEGATIVE_TTL` | `30s` | How long a missing code is remembered as missing |

The URL can also carry go-redis options such as `?dial_timeout=2s`. If you
don't set them, the service uses short timeouts (1s to connect, 500ms to read
and write) so a slow Redis does not slow down requests.

## Authentication

| Variable | Default | Description |
| --- | --- | --- |
| `AUTH_ENABLED` | `true` in production, `false` otherwise | Require an API key on `/api/v1` routes. Needs `DATABASE_URL`. |

## Admin panel

The panel needs PostgreSQL; without `DATABASE_URL` it is not started.

| Variable | Default | Description |
| --- | --- | --- |
| `ADMIN_ADDR` | `:8081` | Address for the admin panel. Set to empty to turn it off. Do not expose it to the internet. |
| `ADMIN_SECURE_COOKIE` | `true` in production, `false` otherwise | Mark the session cookie `Secure`. Leave it on whenever the panel is reached over HTTPS. |

## Rate limiting

Applies to creating links only.

| Variable | Default | Description |
| --- | --- | --- |
| `RATE_LIMIT_ENABLED` | `true` | Turn rate limiting on or off |
| `RATE_LIMIT_REQUESTS` | `100` | Links one client may create per window. A batch counts each link. |
| `RATE_LIMIT_WINDOW` | `1m` | Time for the full quota to refill |

Clients can burst up to the full quota at once, then it refills evenly over
the window. With Redis, all instances share one limit per client.

## Click tracking

| Variable | Default | Description |
| --- | --- | --- |
| `ANALYTICS_BUFFER_SIZE` | `10000` | Clicks held in memory before new ones are dropped |
| `ANALYTICS_BATCH_SIZE` | `500` | Clicks saved per database write |
| `ANALYTICS_FLUSH_INTERVAL` | `2s` | Longest a click waits before being saved. Only used without Redis. |
| `UNIQUE_VISITORS` | `true` | Count distinct visitors per link and day, and keep each visitor on one variant of a split link for the day. Counts live in Redis when it is set, in memory otherwise. |

## Metrics and tracing

| Variable | Default | Description |
| --- | --- | --- |
| `METRICS_ADDR` | `:9090` | Address for Prometheus `/metrics`. Set to empty to turn it off. |
| `TRACING_ENABLED` | on if an OTLP endpoint is set | Send OpenTelemetry traces |
| `TRACING_SAMPLE_RATIO` | `0.1` | Share of new traces to keep, from 0 to 1. Traces started by a caller follow the caller's choice. |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | | Where to send traces, e.g. `http://otel-collector:4318` |

Any other standard `OTEL_*` variable works too, such as
`OTEL_EXPORTER_OTLP_HEADERS` or `OTEL_RESOURCE_ATTRIBUTES`.

## Production checklist

- `APP_ENV=production`
- `BASE_URL` set to your real domain
- `DATABASE_URL` and `REDIS_URL` set, ideally with TLS
- `TRUSTED_PROXIES` set to your load balancer's addresses
- At least one API key created with `keyctl`
- An admin account created with `keyctl admin create`, and `ADMIN_ADDR`
  reachable only from inside your network
- `CLICK_RETENTION_MONTHS` set if raw clicks should not be kept forever
- Something scraping `METRICS_ADDR`
