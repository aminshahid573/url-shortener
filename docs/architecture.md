# How it works

```
 browser ──▶ frontend (nginx) ──/api──┐
                                       ▼
 visitor ──────────────────────▶ Go server ──▶ Redis: cache, rate limits, click stream, visitor counts
                                       │
                                       ▼
                                  PostgreSQL: links, keys, clicks, stats
```

The Go server is one binary. Run as many copies as you like; they share state
through PostgreSQL and Redis. It listens on three ports: the API and
redirects, the admin panel, and Prometheus metrics.

`internal/shortener` holds the rules for links and knows nothing about HTTP,
SQL or Redis. Storage, the cache and the HTTP handlers sit around it.

## A redirect

1. Look the code up in Redis. On a hit, skip the database.
2. On a miss, ask PostgreSQL and cache the answer. If many requests miss on
   the same code at once, only one of them queries the database.
3. Unknown codes are cached too, for 30 seconds, so random codes can't hammer
   the database.
4. Expired or disabled links get `410`.
5. For a split link, pick a variant (see below).
6. Hand the click off without waiting and answer `302`.

It's a `302` with `no-store`, not a `301`, because browsers keep `301`s
forever: clicks would go uncounted and deleted links would keep working.

## Clicks

Clicks never slow down a redirect and shouldn't get lost.

The handler drops each click into a buffer. A background loop sends batches
to a Redis Stream. Every server reads the stream in one consumer group, so
each click is handled once, and a click is only acknowledged after it is in
PostgreSQL. If a server dies mid-batch, another one picks up its clicks after
30 seconds.

That can deliver a click twice, so every click gets an ID before it leaves the
server, and the database skips IDs it already has. If Redis is down, clicks go
straight to PostgreSQL with the same IDs. Without Redis at all, they are
buffered in memory and written every 2 seconds.

Bots and link previews (Slack, WhatsApp and friends fetch every link that's
shared) are redirected but not counted.

## Stats

Counting rows gets slow once a link has millions of clicks, so small summary
tables (totals, per day, per referrer, per device, per variant) are updated in
the same SQL statement that inserts the clicks. They can't drift from the raw
data, and a stats request reads a handful of rows.

Since stats never read raw clicks, the `clicks` table can be trimmed. It's
partitioned by month. Once an hour one server (an advisory lock picks which)
creates the next months' partitions and drops months older than
`CLICK_RETENTION_MONTHS`, which is instant compared to a big `DELETE`.

## Unique visitors

Counting unique visitors normally means storing IP addresses. Here, each
redirect computes an HMAC of the link code, IP address and user agent, keyed
with a random salt for that day. The salt lives in Redis and is deleted after
two days; after that nobody can tell which address an ID came from.

The IDs go into a HyperLogLog per link and day: at most 12 KB each, about 1%
error, and adding the same visitor twice changes nothing. IPv6 addresses are
cut to their `/64` first, since phones keep changing the rest.

## Split links

The visitor ID is already a random-looking 64-bit number, so `id mod total
weight` picks the variant. The same visitor gets the same variant all day,
with no cookies. Without an ID the pick is random. Clicks are counted by
variant name.

## When Redis is down

Redis calls go through a circuit breaker. After 5 failures in a row it opens,
and for 5 seconds calls fail at once instead of waiting for timeouts. Then one
call is let through to test.

Meanwhile lookups go to PostgreSQL, rate limits are skipped, clicks are
written directly, and requests with an `Idempotency-Key` get `503`. Changing
or deleting a link fails, because the old cached value couldn't be cleared.
In a local test, redirects took under 3 ms once the breaker had opened.

## Rate limits, retries and keys

- **Rate limits** use GCRA. With Redis it's a Lua script, so all servers share
  one limit per client. If the limiter breaks, requests are allowed.
- **Client IPs** come from the connection. `X-Forwarded-For` is only read when
  the connection is from `TRUSTED_PROXIES`, right to left, so it can't be
  faked.
- **Idempotency keys** are claimed with `SET NX`, so only one request wins.
  Its response is kept for 24 hours. Server errors aren't kept, so they can
  be retried.
- **API keys** are `usk_` plus 40 random characters. Only a SHA-256 hash is
  stored. A slow hash like bcrypt isn't needed for random keys that long.

## Admin panel

Server-rendered with `html/template` and no JavaScript, so the
Content-Security-Policy can forbid scripts entirely. Passwords use
PBKDF2-SHA256 with 600,000 iterations. Sessions are random tokens in an
`HttpOnly`, `SameSite=Strict` cookie, stored hashed, valid for 12 hours.
Forms carry CSRF tokens, logins are rate limited, and every change is written
to an audit log.

## Frontend

A React app built with Vite, served by nginx. nginx also forwards `/api` to
the Go server, so the browser only talks to one origin and no CORS is needed.
The API key is kept in the browser's local storage. There are no inline
scripts or styles, which keeps the CSP strict.

## Migrations and shutdown

Migrations are SQL files built into the binary. They run under a PostgreSQL
advisory lock, one transaction each, so several servers starting at once
don't clash.

On `SIGTERM` the server stops taking connections, lets running requests
finish, sends buffered clicks, finishes the current stream batch, and then
closes its connections.
