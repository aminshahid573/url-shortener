# Operations

## Health checks

- `/healthz`: the process is up. Always `200`.
- `/readyz`: PostgreSQL and Redis are reachable. `503` if not.

## Logs

JSON on stdout, one line per request with method, path, status and duration.
Every line carries a `request_id` (taken from `X-Request-ID` if the client
sent one), and a `trace_id` when tracing is on.

## Metrics

Served on `METRICS_ADDR` (`:9090`), never on the public port.

| Metric | |
| --- | --- |
| `urlshort_http_requests_total` | requests by `method`, `route` and `code` |
| `urlshort_http_request_duration_seconds` | latency by route |
| `urlshort_http_requests_in_flight` | requests being served now |
| `urlshort_cache_lookups_total` | cache lookups by `result`: hit, miss, error |
| `urlshort_redis_breaker_state` | 0 normal, 1 testing, 2 Redis skipped |
| `urlshort_click_stream_length` | clicks waiting in Redis |
| `urlshort_click_stream_pending` | clicks taken but not saved yet |
| `urlshort_click_stream_fallback_total` | clicks written straight to PostgreSQL |
| `urlshort_clicks_dropped_total` | clicks lost to a full buffer |
| `urlshort_bot_clicks_total` | redirects served to bots |
| `urlshort_db_pool_*` | connection pool usage |

`route` is the pattern, like `GET /{code}`, so the number of series stays
small.

A few queries:

```promql
# requests per second by route
sum by (route) (rate(urlshort_http_requests_total[5m]))

# p99 redirect latency
histogram_quantile(0.99, sum by (le) (rate(urlshort_http_request_duration_seconds_bucket{route="GET /{code}"}[5m])))

# cache hit ratio
sum(rate(urlshort_cache_lookups_total{result="hit"}[5m])) / sum(rate(urlshort_cache_lookups_total[5m]))
```

## Alerts

The production overlay ships these:

| Alert | Fires when |
| --- | --- |
| `UrlShortenerHighErrorRate` | over 1% of requests fail for 10 minutes |
| `UrlShortenerSlowRedirects` | p99 redirect latency is over 100 ms for 10 minutes |
| `UrlShortenerRedisBreakerOpen` | Redis has been skipped for 2 minutes |
| `UrlShortenerClickBacklog` | over 100,000 clicks waiting for 15 minutes |
| `UrlShortenerClicksDropped` | any click dropped in 15 minutes |

## Tracing

Set `OTEL_EXPORTER_OTLP_ENDPOINT` and every request, SQL query, Redis command
and click batch gets a span. Incoming `traceparent` headers are followed. To
see traces locally:

```sh
TRACING_ENABLED=true docker compose --profile tracing up --build
```

Then open Jaeger at http://localhost:16686.

## When things go wrong

**Redis is down.** `urlshort_redis_breaker_state` is 2. Redirects keep working
from PostgreSQL and creating links still works, without rate limits.
Changing or deleting links fails until Redis is back, and requests with an
`Idempotency-Key` get `503`. It recovers on its own.

**Clicks pile up.** `urlshort_click_stream_length` keeps growing when
PostgreSQL is slow or failing. Look for `store clicks, will retry` in the
logs, and at `urlshort_db_pool_acquire_wait_seconds_total`. Nothing is lost;
the backlog drains once the database is fine.

**Clicks are dropped.** The in-memory buffer filled up. Raise
`ANALYTICS_BUFFER_SIZE` or add replicas.

**Broken stream entries** end up in `urlshort:clicks:dead`:
`redis-cli XRANGE urlshort:clicks:dead - + COUNT 10`.

**Lots of `429`s.** Raise `RATE_LIMIT_REQUESTS`. If every client seems to share
one limit, `TRUSTED_PROXIES` is probably not set.

**Lots of `401`s.** The key is missing, wrong or revoked; `keyctl list` shows
which keys exist.

**An abusive link.** Open it in the admin panel and disable it. It stops
redirecting at once, and the reason goes into the audit log.

**A forgotten admin password.**
`kubectl -n url-shortener exec -it deploy/url-shortener -- /keyctl admin passwd -username shahid`.
This also signs that user out everywhere.

**Click partitions.** `clicks_default` should stay empty; the hourly
maintenance moves anything there into monthly partitions. To see where clicks
are: `SELECT tableoid::regclass, count(*) FROM clicks GROUP BY 1;`
