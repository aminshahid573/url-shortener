# Operations

How to watch the service and what to do when something goes wrong.

## Health checks

| Endpoint | Use it for | Returns |
| --- | --- | --- |
| `GET /healthz` | Liveness: is the process alive? | Always `200` |
| `GET /readyz` | Readiness: should it get traffic? | `503` if PostgreSQL or Redis is unreachable |

## Logs

Logs go to stdout as JSON, one line per event. Every request is logged with
its method, path, status, size and duration. Health checks are only logged at
`debug` level.

Each line during a request carries a `request_id`. It comes from the
`X-Request-ID` header if the client sent one, and is returned in the response.
When tracing is on, lines also carry `trace_id` and `span_id`, so you can jump
from a log line to its trace.

```json
{"time":"2026-12-16T06:00:00Z","level":"INFO","msg":"http request","method":"GET","path":"/golang","status":302,"bytes":0,"duration":412000,"request_id":"3f2a9c...","trace_id":"4bf92f..."}
```

## Metrics

Prometheus metrics are served on a separate port (`METRICS_ADDR`, default
`:9090`), so they are never exposed on the public port.

### Requests

| Metric | Type | Description |
| --- | --- | --- |
| `urlshort_http_requests_total` | counter | Requests by `method`, `route` and `code` |
| `urlshort_http_request_duration_seconds` | histogram | Latency by `method` and `route` |
| `urlshort_http_requests_in_flight` | gauge | Requests being served right now |

`route` is the matched pattern, like `GET /{code}`, not the actual path. This
keeps the number of series small.

### Redis

| Metric | Type | Description |
| --- | --- | --- |
| `urlshort_cache_lookups_total` | counter | Cache lookups by `result`: `hit`, `miss` or `error` |
| `urlshort_redis_breaker_state` | gauge | 0 closed (normal), 1 testing, 2 open (Redis skipped) |
| `urlshort_redis_breaker_rejected_total` | counter | Redis calls skipped while the breaker was open |

### Clicks

| Metric | Type | Description |
| --- | --- | --- |
| `urlshort_click_stream_length` | gauge | Clicks waiting in the Redis stream |
| `urlshort_click_stream_pending` | gauge | Clicks handed to an instance but not yet saved |
| `urlshort_click_stream_fallback_total` | counter | Clicks written straight to PostgreSQL because Redis was down |
| `urlshort_clicks_dropped_total` | counter | Clicks lost because the in-memory buffer was full |
| `urlshort_bot_clicks_total` | counter | Redirects served to bots, not counted as clicks |

### Database

| Metric | Type | Description |
| --- | --- | --- |
| `urlshort_db_pool_acquired_conns` | gauge | Connections in use |
| `urlshort_db_pool_idle_conns` | gauge | Idle connections |
| `urlshort_db_pool_total_conns` | gauge | Open connections |
| `urlshort_db_pool_max_conns` | gauge | Pool size |
| `urlshort_db_pool_acquire_wait_seconds_total` | counter | Total time spent waiting for a free connection |

Standard Go runtime and process metrics (`go_*`, `process_*`) are included too.

### Useful queries

```promql
# Requests per second by route
sum by (route) (rate(urlshort_http_requests_total[5m]))

# Share of requests that failed
sum(rate(urlshort_http_requests_total{code=~"5.."}[5m]))
  / sum(rate(urlshort_http_requests_total[5m]))

# p99 redirect latency
histogram_quantile(0.99,
  sum by (le) (rate(urlshort_http_request_duration_seconds_bucket{route="GET /{code}"}[5m])))

# Cache hit ratio
sum(rate(urlshort_cache_lookups_total{result="hit"}[5m]))
  / sum(rate(urlshort_cache_lookups_total[5m]))
```

## Alerts

The production Kubernetes overlay ships these alerts
(`deploy/k8s/overlays/production/prometheusrule.yaml`):

| Alert | Fires when |
| --- | --- |
| `UrlShortenerHighErrorRate` | More than 1% of requests fail with `5xx` for 10 minutes |
| `UrlShortenerSlowRedirects` | p99 redirect latency is over 100ms for 10 minutes |
| `UrlShortenerRedisBreakerOpen` | Redis has been skipped for 2 minutes |
| `UrlShortenerClickBacklog` | Over 100,000 clicks waiting for 15 minutes |
| `UrlShortenerClicksDropped` | Any clicks dropped in the last 15 minutes |

## Tracing

Set `OTEL_EXPORTER_OTLP_ENDPOINT` to your OpenTelemetry collector and tracing
turns on:

```sh
OTEL_EXPORTER_OTLP_ENDPOINT=http://otel-collector:4318
TRACING_SAMPLE_RATIO=0.05
```

Spans are created for:

- every HTTP request except health checks, named after the route
- every PostgreSQL query
- every Redis command or pipeline (command names only, never values)
- every batch of clicks saved from the stream

The service continues traces started by the caller through the standard
`traceparent` header.

With Docker Compose, you can see traces in Jaeger:

```sh
TRACING_ENABLED=true docker compose --profile tracing up --build -d
```

Then open http://localhost:16686.

## Troubleshooting

### Redis is down

You will see `urlshort_redis_breaker_state` at 2 and a log line
`redis circuit breaker changed state`.

The service keeps redirecting, reading from PostgreSQL instead. While Redis is
down:

- creating links works, without rate limits
- requests with an `Idempotency-Key` get `503`
- changing or deleting links fails with `500`, to avoid stale cached
  redirects
- clicks are written straight to PostgreSQL

Once Redis is back, the breaker closes on its own within a few seconds.

### Clicks are piling up

If `urlshort_click_stream_length` keeps growing, instances are not saving
clicks fast enough, or PostgreSQL is failing. Check:

- logs for `store clicks, will retry`
- `urlshort_db_pool_acquire_wait_seconds_total`: if it climbs fast, raise
  `DATABASE_MAX_CONNS` or add replicas
- PostgreSQL itself

Nothing is lost while the stream grows. Once PostgreSQL recovers, the backlog
is worked off. The stream is capped at about one million entries.

### Malformed clicks

Stream entries that cannot be read are moved to a dead-letter stream. Look at
them with:

```sh
redis-cli XLEN urlshort:clicks:dead
redis-cli XRANGE urlshort:clicks:dead - + COUNT 10
```

### Clicks are being dropped

`urlshort_clicks_dropped_total` going up means the in-memory buffer filled
faster than it could be sent. Raise `ANALYTICS_BUFFER_SIZE`, add replicas, or
check whether Redis or PostgreSQL is slow.

### Lots of `429` responses

Clients are creating links faster than `RATE_LIMIT_REQUESTS` per
`RATE_LIMIT_WINDOW`. If they are legitimate, raise the limit. If everyone
seems to share one limit, check `TRUSTED_PROXIES`: without it, every request
looks like it comes from your load balancer.

### Lots of `401` responses

The client's key is missing, mistyped or revoked. Check with:

```sh
keyctl list
```

### Abusive links

Disable the link in the admin panel (Links, then the link, then Moderation).
It stops redirecting at once with `410 link_disabled`, and stays visible to
its owner. The reason you give is kept in the audit log. Deleting removes the
link and its stats for good.

### Lost admin password

Set a new one from the server; this also signs out the user's sessions:

```sh
kubectl -n url-shortener exec -i deploy/url-shortener -- /keyctl admin passwd -username shahid
```

## Click partitions

Raw clicks are stored in one partition per month. Partitions are created
three months ahead and old ones are dropped according to
`CLICK_RETENTION_MONTHS`; see [architecture.md](architecture.md#stats). To
see where clicks are:

```sql
SELECT tableoid::regclass AS partition, count(*) FROM clicks GROUP BY 1 ORDER BY 1;
```

`clicks_default` should stay empty. Rows only land there if maintenance has
not run for months, and the next run moves them out. Maintenance logs
`created click partition` and `dropped click partition past retention` when
it changes something, and `maintain click partitions` when it fails, most
often because a long transaction held a lock for more than 5 seconds. It
retries every hour.
