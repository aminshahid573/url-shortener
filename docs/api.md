# API

All API routes are under `/api/v1` and use JSON. The full contract is in
[`api/openapi.yaml`](../api/openapi.yaml), also served at
`/api/v1/openapi.yaml`.

| Method | Path | What it does |
| --- | --- | --- |
| `POST` | `/api/v1/links` | Create a link |
| `POST` | `/api/v1/links/batch` | Create up to 100 links |
| `GET` | `/api/v1/links` | List your links |
| `GET` | `/api/v1/links/{code}` | Get a link |
| `PATCH` | `/api/v1/links/{code}` | Change a link |
| `DELETE` | `/api/v1/links/{code}` | Delete a link |
| `GET` | `/api/v1/links/{code}/stats` | Click stats |
| `GET` | `/api/v1/links/{code}/qr` | QR code |
| `GET` | `/{code}` | Redirect |
| `GET` | `/healthz` | Liveness probe |
| `GET` | `/readyz` | Readiness probe |

## Authentication

When `AUTH_ENABLED=true`, every `/api/v1` request needs an API key:

```
Authorization: Bearer usk_...
```

Without it you get `401`. See [getting-started.md](getting-started.md#api-keys)
for creating keys.

A key only sees its own links. Asking for a link that belongs to another key
returns `404`, the same as a link that does not exist.

Redirects, health checks and the OpenAPI document never need a key.

## Create a link

```sh
curl -X POST localhost:8080/api/v1/links \
  -H 'Content-Type: application/json' \
  -d '{
    "url": "https://go.dev/doc",
    "alias": "go-docs",
    "expires_at": "2027-06-01T00:00:00Z"
  }'
```

Only `url` is required.

- `alias`: your own code, 3 to 32 characters from `A-Z a-z 0-9 _ -`. Without
  it you get a random 7 character code.
- `expires_at`: when the link stops working. Must be in the future.

Response `201 Created`:

```json
{
  "code": "go-docs",
  "short_url": "http://localhost:8080/go-docs",
  "url": "https://go.dev/doc",
  "created_at": "2026-12-16T06:00:00Z",
  "expires_at": "2027-06-01T00:00:00Z"
}
```

The URL must:

- use `http` or `https`
- be at most 2048 characters
- not contain a username or password
- point to a public host, not `localhost` or a private IP
- not point back to the shortener itself

Some aliases are reserved because they clash with routes: `api`, `healthz`,
`readyz`, `metrics`, `static`, `admin`.

## Split links

A split link sends each visitor to one of several destinations, for A/B
tests or a gradual rollout. Send `variants` instead of `url`:

```sh
curl -X POST localhost:8080/api/v1/links \
  -H 'Content-Type: application/json' \
  -d '{
    "alias": "pricing",
    "variants": [
      {"name": "control", "url": "https://example.com/pricing", "weight": 3},
      {"name": "annual-first", "url": "https://example.com/pricing?v=annual", "weight": 1}
    ]
  }'
```

- 2 to 10 variants. Each URL follows the same rules as `url`.
- `weight` is 1 to 1000, default 1. Traffic is split in proportion, so the
  example sends 75% to `control`.
- `name` is up to 32 characters from `a-z 0-9 _ -`. It defaults to `a`, `b`,
  `c` and so on by position. Clicks are counted by name, so a variant keeps
  its count when you change its URL or weight.

The response has the variants, and `url` is set to the first one so clients
that only read `url` still get a working destination.

A visitor keeps getting the same variant for the rest of the UTC day, as
long as unique visitors are counted (the default). Otherwise each redirect
picks at random.

## Create many links

Send up to 100 links in one request:

```sh
curl -X POST localhost:8080/api/v1/links/batch \
  -H 'Content-Type: application/json' \
  -d '{
    "links": [
      {"url": "https://go.dev"},
      {"url": "https://pkg.go.dev", "alias": "pkg"}
    ]
  }'
```

Each item is handled on its own. One failing item does not stop the others.
The response is `200` with one result per item, in the same order:

```json
{
  "created": 1,
  "failed": 1,
  "results": [
    {"index": 0, "status": 201, "link": {"code": "Xk29fPq", "...": "..."}},
    {"index": 1, "status": 409, "error": {"code": "alias_taken", "message": "alias is already in use"}}
  ]
}
```

`status` is what the item would have returned as a single request.

A batch counts as one request per item against the rate limit.

## List your links

```sh
curl 'localhost:8080/api/v1/links?limit=20'
```

Links come newest first. `limit` is 1 to 100, default 20.

```json
{
  "links": [{"code": "go-docs", "...": "..."}],
  "next_cursor": "eyJ0IjoiMjAyNi0xMi0xNlQwNjowMDowMFoiLCJjIjoiZ28tZG9jcyJ9"
}
```

To get the next page, pass `next_cursor` back:

```sh
curl 'localhost:8080/api/v1/links?limit=20&cursor=eyJ0Ijoi...'
```

When there is no `next_cursor`, you are on the last page. Pages stay correct
while links are being added or removed.

## Get, change and delete a link

```sh
curl localhost:8080/api/v1/links/go-docs
```

Change the destination, the variants, the expiry, or several at once.
Fields you leave out stay the same:

```sh
curl -X PATCH localhost:8080/api/v1/links/go-docs \
  -H 'Content-Type: application/json' \
  -d '{"url": "https://go.dev/learn"}'
```

Remove the expiry by setting it to `null`:

```sh
curl -X PATCH localhost:8080/api/v1/links/go-docs \
  -H 'Content-Type: application/json' \
  -d '{"expires_at": null}'
```

For split links:

- `"variants": [...]` replaces the variants (or turns an ordinary link into
  a split link)
- `"variants": null` or `[]` turns it back into an ordinary link that keeps
  its current `url`
- `"url": "..."` sends all traffic to one place and drops the variants

`url` and `variants` cannot be sent together.

Delete a link and its stats:

```sh
curl -X DELETE localhost:8080/api/v1/links/go-docs
```

Returns `204 No Content`. The short URL stops working right away.

## Stats

```sh
curl 'localhost:8080/api/v1/links/go-docs/stats?days=7'
```

`days` is 1 to 365, default 30.

```json
{
  "code": "go-docs",
  "total_clicks": 42,
  "last_clicked_at": "2026-12-16T05:58:12Z",
  "daily": [
    {"date": "2026-12-10", "clicks": 0, "visitors": 0},
    {"date": "2026-12-11", "clicks": 12, "visitors": 9}
  ],
  "top_referrers": [
    {"referrer": "news.ycombinator.com", "clicks": 30},
    {"referrer": "(direct)", "clicks": 12}
  ],
  "devices": [
    {"device": "mobile", "clicks": 25},
    {"device": "desktop", "clicks": 17}
  ]
}
```

- `daily` has one entry per day, including days with no clicks. Days are in UTC.
- `top_referrers` shows the 10 most common referring sites. `(direct)` means
  no referrer.
- `devices` is one of `desktop`, `mobile`, `tablet` or `other`.
- `visitors` counts distinct visitors per day, to within about 1%. A visitor
  is an address and browser; the same person counts again on another day.
  It is left out when unique visitors are turned off with
  `UNIQUE_VISITORS=false`. See [architecture.md](architecture.md#unique-visitors)
  for how this works without storing IP addresses.
- Split links also get `variants`, the clicks per variant:

```json
"variants": [
  {"name": "control", "url": "https://example.com/pricing", "weight": 3, "clicks": 310},
  {"name": "annual-first", "url": "https://example.com/pricing?v=annual", "weight": 1, "clicks": 98}
]
```

Not counted as clicks:

- Crawlers and link previews (Slack, WhatsApp, Facebook, Google and others)
- `HEAD` requests

Stats can lag a second or two behind, because clicks are saved in batches.

## QR code

```sh
curl -o go-docs.png 'localhost:8080/api/v1/links/go-docs/qr?size=512'
curl -o go-docs.svg 'localhost:8080/api/v1/links/go-docs/qr?format=svg'
```

- `format`: `png` (default) or `svg`
- `size`: 64 to 1024 pixels, default 256

The response has an `ETag`. Send it back in `If-None-Match` to get a
`304 Not Modified` instead of the image again.

## Redirect

```sh
curl -i localhost:8080/go-docs
```

```
HTTP/1.1 302 Found
Location: https://go.dev/doc
Cache-Control: no-store
```

- Unknown code: `404`
- Expired link: `410 Gone`
- Link disabled by an administrator: `410 Gone`

The redirect is a `302` and is not cached by browsers. This way every visit is
counted, and a deleted or changed link takes effect immediately.

## Safe retries

If a create request times out, you cannot tell whether the link was made.
Retrying might create a second one. To avoid that, send an
`Idempotency-Key` header with any unique value:

```sh
curl -X POST localhost:8080/api/v1/links \
  -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: 5d1f6c1e-checkout-42' \
  -d '{"url": "https://go.dev"}'
```

Send the same request again with the same key and you get the first response
back, with `Idempotent-Replayed: true`. Nothing new is created.

- Same key, different body: `422` with code `idempotency_key_reused`
- Same key while the first request is still running: `409`, retry shortly
- If the first request failed with a `5xx`, the retry runs normally

Keys are kept for 24 hours and are separate for each API key. This works on
`POST /api/v1/links` and `POST /api/v1/links/batch`.

## Rate limits

Creating links is limited per API key, or per IP address when
authentication is off. The default is 100 links per minute. Every limited
response has these headers:

```
RateLimit-Limit: 100
RateLimit-Remaining: 97
RateLimit-Reset: 2
```

`RateLimit-Reset` is the number of seconds until the full quota is back.

When you go over, you get `429 Too Many Requests` with a `Retry-After` header
in seconds. A batch bigger than the whole limit gets `429` without
`Retry-After`, because waiting will not help.

## Errors

All errors look like this:

```json
{
  "error": {
    "code": "validation_failed",
    "message": "must use http or https",
    "field": "url"
  }
}
```

`field` is only set for validation errors.

| Status | Code | Meaning |
| --- | --- | --- |
| 400 | `bad_request` | Bad JSON, unknown fields, bad query parameters |
| 401 | `unauthorized` | Missing or invalid API key |
| 404 | `not_found` | No such link, or it belongs to another key |
| 409 | `alias_taken` | The alias is already used |
| 409 | `request_in_progress` | Same `Idempotency-Key` still running |
| 410 | `expired` | The link has expired |
| 410 | `link_disabled` | An administrator has disabled the link |
| 413 | `bad_request` | Body too large (16 KB, or 512 KB for a batch) |
| 415 | `bad_request` | `Content-Type` is not `application/json` |
| 422 | `validation_failed` | The data is valid JSON but not allowed |
| 422 | `idempotency_key_reused` | Same key, different body |
| 429 | `rate_limited` | Too many requests |
| 500 | `internal_error` | Something broke on the server |
| 503 | `unavailable` | Could not check the `Idempotency-Key`, retry later |

## Health checks

- `GET /healthz` returns `200` while the process is running.
- `GET /readyz` also checks PostgreSQL and Redis. It returns `503` if one of
  them is down:

```json
{"status": "degraded", "checks": {"postgres": "ok", "redis": "unavailable"}}
```
