# Architecture

This page explains how the service works and why it is built this way.

## Overview

```
                 ┌──────────────────────────────┐
  client ──────▶ │  HTTP server                 │
                 │  middleware: request ID,     │
                 │  tracing, logs, metrics,     │
                 │  auth, rate limit            │
                 └──────┬──────────────┬────────┘
                        │              │ clicks
              lookups   │              ▼
                        │        ┌───────────┐
                 ┌──────▼─────┐  │  Redis    │  stream of clicks
                 │ Redis cache│  │  Stream   │──────────────┐
                 └──────┬─────┘  └───────────┘              │
                        │ miss                              ▼
                 ┌──────▼────────────────────────────────────────┐
                 │  PostgreSQL: links, api_keys, clicks, rollups │
                 └───────────────────────────────────────────────┘
```

It is one Go binary. You can run as many copies as you like; they share state
through PostgreSQL and Redis. The same binary also serves the admin panel on
a separate port, and Prometheus metrics on a third.

## Code layout

```
cmd/server             main program: wiring, startup, shutdown
cmd/keyctl             command line tool for API keys and admin accounts
api                    OpenAPI document
internal/shortener     links: codes, validation, business rules
internal/httpapi       routes, handlers, middleware
internal/storage       PostgreSQL and in-memory storage, migrations
internal/cache         Redis cache in front of storage
internal/analytics     click types, stats, user agent parsing
internal/visitors      anonymous visitor IDs and unique visitor counts
internal/admin         admin accounts, sessions and the audit log
internal/adminweb      the admin panel: server-rendered pages, no JavaScript
internal/clickstream   moving clicks through Redis Streams
internal/ratelimit     rate limiters, in memory and in Redis
internal/idempotency   storing responses for Idempotency-Key
internal/auth          API keys
internal/breaker       circuit breaker for Redis
internal/metrics       Prometheus metrics
internal/tracing       OpenTelemetry setup
internal/config        environment variables
internal/logx          adds request and trace IDs to logs
deploy/k8s             Kubernetes manifests
deploy/argocd          Argo CD project and applications
deploy/terraform/aws   VPC, EKS, RDS and ElastiCache
test/e2e               end-to-end test on a kind cluster
loadtest               k6 load tests
```

`internal/shortener` does not know about HTTP, SQL or Redis. It talks to a
small `Repository` interface, so the same rules apply whether links live in
PostgreSQL, in memory, or behind the cache.

## Following a short link

1. The request reaches `GET /{code}`.
2. The cache is checked. A hit skips the database.
3. On a miss, PostgreSQL is queried and the result is cached. If many
   requests miss on the same code at the same time, only one of them queries
   the database and the rest wait for its answer.
4. If the code does not exist, that is cached too, for 30 seconds. This stops
   someone from hammering the database with random codes.
5. Expired links, and links disabled by an administrator, get `410`.
6. For a split link, one variant is picked in proportion to the weights.
7. A click is handed off without waiting, and the client gets its `302`.

The redirect is a `302` with `Cache-Control: no-store`, not a `301`. Browsers
keep `301` redirects forever, which would hide clicks and keep deleted links
working.

## Recording clicks

Clicks must never slow down redirects, and they should not get lost.

With Redis:

1. The handler drops the click into an in-memory buffer and returns.
2. A background loop sends buffered clicks to a Redis Stream every 20ms or
   every 256 clicks, whichever comes first.
3. Every instance reads from the stream as part of one consumer group, so
   each click is processed by exactly one instance.
4. A click is only acknowledged after it is saved to PostgreSQL.
5. If an instance crashes before acknowledging, its clicks are taken over by
   another instance after 30 seconds.

Taking over clicks means one could be saved twice. To prevent that, every
click gets a unique ID before it leaves the instance. The `clicks` table has a
unique index on that ID, so a second insert is skipped.

If Redis is down, clicks are written straight to PostgreSQL with the same IDs.
If the in-memory buffer is full, new clicks are dropped and counted in a
metric rather than blocking requests. Stream entries that cannot be read are
moved to `urlshort:clicks:dead` instead of blocking the others.

Without Redis, clicks are buffered in memory and written every 2 seconds.

Crawlers and link preview bots (Slack, WhatsApp, Facebook and others fetch
every shared link) still get redirected but are not counted.

## Stats

Counting rows on every stats request gets slow once a link has millions of
clicks. Instead, small summary tables are kept up to date:

- `click_totals`: total clicks and last click per link
- `click_daily`: clicks per link per day
- `click_referrers`: clicks per link per referring site
- `click_devices`: clicks per link per device type

- `click_variants`: clicks per variant of a split link

These are updated in the same SQL statement that inserts the raw clicks, so
they can never disagree with the raw data. A stats request reads only a few
small rows.

Because stats never read the raw `clicks` table, it can be trimmed. It is
partitioned by month, with a default partition that catches anything
unexpected. Every instance runs maintenance hourly; an advisory lock lets one
do it at a time. It creates partitions three months ahead, moves stray rows
out of the default partition, and drops months older than
`CLICK_RETENTION_MONTHS` in one cheap statement instead of a huge `DELETE`.
Changes run with a 5 second `lock_timeout`, so they never leave inserts
queued behind a long transaction.

Raw clicks are still needed for one thing: recognising a click that the
stream delivers twice. Unique indexes on a partitioned table must include the
partition key, so the index is on `(event_id, clicked_at)`. A redelivered
click carries its original timestamp, so it still collides.

## Unique visitors

Counting unique visitors usually means storing IP addresses. This service
does not.

1. On a redirect, the visitor ID is an HMAC-SHA256 of the link code, the
   client address and the user agent, keyed with a random salt for the
   current UTC day.
2. The first instance to need a day's salt creates it in Redis with
   `SET NX GET`; the rest read it. It expires two days after the day starts.
3. The ID travels with the click through the stream and is added to a
   HyperLogLog per link and day (`PFADD`). It is never written to PostgreSQL.

Once a salt is gone, nobody, including whoever runs the server, can tell
which address an ID came from or link IDs across days. Including the code
means the same person has unrelated IDs on different links.

A HyperLogLog counts distinct items in at most 12 KB with a standard error
of 0.81%, however many visitors there are. Adding an item twice changes
nothing, so a click delivered twice by the stream is not counted twice.
IPv6 addresses are cut to their `/64` network first, because phones rotate
the rest of the address and would otherwise look like many visitors.

## Split links

A split link has 2 to 10 weighted variants. The visitor ID, which is already
a uniform 64-bit hash, decides the variant: `id mod total weight` falls into
one variant's range. So a visitor sees the same variant all day, without
cookies, and changes to weights only move the share of visitors they have
to. Without a visitor ID the pick is random.

Clicks carry the variant name, and stats count them by name, so changing a
variant's URL or weight keeps its history.

## Rate limiting

Creating links is limited per API key, or per IP address when authentication
is off.

Without Redis, each instance keeps its own token bucket per client. With
Redis, a Lua script implements the same limit (using the GCRA algorithm) and
uses Redis's clock, so all instances share one limit.

If the limiter itself fails, requests are let through. A broken limiter
should not take the API down.

The client IP comes from the TCP connection. `X-Forwarded-For` is only used
when the connection comes from an address in `TRUSTED_PROXIES`, and it is read
from right to left, so a client cannot fake its address.

## When Redis is down

Every Redis call goes through a circuit breaker. After 5 failures in a row it
opens, and for the next 5 seconds Redis calls fail instantly instead of
waiting for a timeout. Then one test call is let through: if it works, the
breaker closes again.

While Redis is down:

- Lookups go straight to PostgreSQL
- Rate limits are not enforced
- Requests with an `Idempotency-Key` get `503`
- Clicks are written straight to PostgreSQL
- Deleting or changing a link fails, because the old cached value could not
  be removed and would keep redirecting

Measured locally: with Redis killed, the first redirect took 0.44 seconds,
and every redirect after the breaker opened took under 3 ms.

## Safe retries

The first request with a given `Idempotency-Key` claims it in Redis with
`SET NX`, which only one request can win. Its response is stored for 24
hours, and repeats get that stored response. The request body is hashed, so
reusing a key for a different request is caught. Server errors are not
stored, so they can be retried.

## API keys

A key looks like `usk_` followed by 40 random characters. The first 8 are the
key's ID; the rest are secret. Only a SHA-256 hash of the full key is stored,
and checking it uses a constant time comparison.

A slow password hash like bcrypt is not needed: the keys are random and long
enough that guessing is hopeless, and a fast hash keeps every request quick.

## Admin panel

The panel listens on its own port, so it can be kept off the public ingress
entirely. Pages are rendered on the server with `html/template` and there is
no JavaScript, which lets the Content Security Policy forbid scripts
altogether. Charts are SVG drawn on the server.

- Passwords are hashed with PBKDF2-SHA256 at 600,000 iterations. Logging in
  as an unknown user takes as long as a wrong password, so usernames cannot
  be discovered by timing.
- Sessions are random 256-bit tokens in an `HttpOnly`, `SameSite=Strict`
  cookie. Only their SHA-256 hash is stored, and they expire after 12 hours.
- Every form carries a CSRF token, and requests from another origin are
  refused as well.
- Failed logins are rate limited per IP address.
- Every sign-in, failed sign-in and change goes to an audit log.

## Database migrations

Migrations are plain SQL files in `internal/storage/postgres/migrations`,
built into the binary. Before running them, the server takes a PostgreSQL
advisory lock, so several instances starting at once do not run them twice.
Each migration runs in its own transaction.

## Shutting down

On `SIGTERM` the server:

1. stops accepting new connections and waits up to `HTTP_SHUTDOWN_TIMEOUT`
   for running requests,
2. sends any buffered clicks,
3. stops reading the click stream after finishing the current batch,
4. flushes traces and closes database and Redis connections.

## URL validation

Destination URLs must use `http` or `https`, have a public host, and contain
no username or password. Hosts like `localhost`, private IP ranges, and
shorthand forms browsers treat as IPs (such as `0x7f.1`, which means
`127.0.0.1`) are rejected.

Fuzz testing found a bug in an earlier version of these checks: a URL could
pass the length check and then grow past the limit once escaped. The input
that found it is kept in `internal/shortener/testdata/fuzz` and runs with the
normal tests.
