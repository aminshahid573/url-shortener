# API

Everything is under `/api/v1` and speaks JSON. The full spec is
[`api/openapi.yaml`](../api/openapi.yaml), also served at `/api/v1/openapi.yaml`.

| Method | Path | |
| --- | --- | --- |
| `POST` | `/api/v1/links` | create a link |
| `POST` | `/api/v1/links/batch` | create up to 100 links |
| `GET` | `/api/v1/links` | list your links |
| `GET` | `/api/v1/links/{code}` | get a link |
| `PATCH` | `/api/v1/links/{code}` | change a link |
| `DELETE` | `/api/v1/links/{code}` | delete a link and its stats |
| `GET` | `/api/v1/links/{code}/stats` | click stats |
| `GET` | `/api/v1/links/{code}/qr` | QR code |
| `GET` | `/{code}` | the redirect |
| `GET` | `/healthz`, `/readyz` | health checks |

## API keys

With `AUTH_ENABLED=true`, every `/api/v1` call needs `Authorization: Bearer usk_...`,
otherwise you get `401`. A key only sees its own links; anyone else's look
like they don't exist (`404`). Redirects and health checks never need a key.

## Create a link

```sh
curl -X POST localhost:8080/api/v1/links \
  -H 'Content-Type: application/json' \
  -d '{"url": "https://go.dev/doc", "alias": "go-docs", "expires_at": "2027-06-01T00:00:00Z"}'
```

`alias` and `expires_at` are optional. Without an alias you get a random
7 character code. Aliases are 3 to 32 characters from `A-Z a-z 0-9 _ -`.

```json
{
  "code": "go-docs",
  "short_url": "http://localhost:8080/go-docs",
  "url": "https://go.dev/doc",
  "created_at": "2026-12-16T06:00:00Z",
  "expires_at": "2027-06-01T00:00:00Z"
}
```

URLs must be `http` or `https`, at most 2048 characters, without a username
or password, and point to a public host (not `localhost`, a private IP, or the
shortener itself). The aliases `api`, `healthz`, `readyz`, `metrics`, `static`
and `admin` are taken.

### Split links

Send `variants` instead of `url` to split traffic between 2 to 10 URLs:

```sh
curl -X POST localhost:8080/api/v1/links \
  -H 'Content-Type: application/json' \
  -d '{
    "alias": "pricing",
    "variants": [
      {"name": "control", "url": "https://example.com/pricing", "weight": 3},
      {"name": "annual", "url": "https://example.com/pricing?v=annual", "weight": 1}
    ]
  }'
```

This sends 75% of visitors to `control`. A visitor gets the same variant for
the rest of the day. `weight` is 1 to 1000 (default 1) and `name` defaults to
`a`, `b`, `c`... Stats are kept per name, so you can change a variant's URL or
weight without losing its count. The response's `url` is the first variant.

### Retrying safely

If a create times out you don't know whether it worked. Send an
`Idempotency-Key` header with any unique value and retry with the same key:
you get the first response back (marked `Idempotent-Replayed: true`) instead
of a second link. Keys last 24 hours. Reusing a key with a different body
gives `422`.

## Create many links

```sh
curl -X POST localhost:8080/api/v1/links/batch \
  -H 'Content-Type: application/json' \
  -d '{"links": [{"url": "https://go.dev"}, {"url": "https://pkg.go.dev", "alias": "pkg"}]}'
```

Each item succeeds or fails on its own. The response is `200` with a result
per item, in order; `status` is what that item would have got on its own.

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

## List your links

```sh
curl 'localhost:8080/api/v1/links?limit=20'
```

Newest first. `limit` is 1 to 100, default 20. If the response has a
`next_cursor`, pass it as `?cursor=...` for the next page.

## Change or delete a link

```sh
curl -X PATCH localhost:8080/api/v1/links/go-docs \
  -H 'Content-Type: application/json' \
  -d '{"url": "https://go.dev/learn", "expires_at": null}'

curl -X DELETE localhost:8080/api/v1/links/go-docs
```

Fields you leave out stay the same. `"expires_at": null` removes the expiry.
`"variants": [...]` makes it a split link; `"variants": null` makes it a
normal link again. Setting `url` also turns a split link back into a normal
one. You can't send `url` and `variants` together.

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
    {"date": "2026-12-15", "clicks": 0, "visitors": 0},
    {"date": "2026-12-16", "clicks": 12, "visitors": 9}
  ],
  "top_referrers": [{"referrer": "news.ycombinator.com", "clicks": 30}, {"referrer": "(direct)", "clicks": 12}],
  "devices": [{"device": "mobile", "clicks": 25}, {"device": "desktop", "clicks": 17}]
}
```

- Days are UTC, and every day in the range is listed.
- `visitors` is unique visitors that day, within about 1%. It's missing when
  `UNIQUE_VISITORS=false`.
- Split links also get `variants`: each one's name, url, weight and clicks.
- Bots, link previews and `HEAD` requests don't count.
- New clicks show up within a few seconds.

## QR code

```sh
curl -o go-docs.png 'localhost:8080/api/v1/links/go-docs/qr?size=512'
curl -o go-docs.svg 'localhost:8080/api/v1/links/go-docs/qr?format=svg'
```

`format` is `png` (default) or `svg`; `size` is 64 to 1024 pixels, default 256.

## Redirect

`GET /{code}` answers `302` with `Cache-Control: no-store`, so every visit is
counted and changes apply right away. Unknown codes get `404`; expired links
and links an admin has disabled get `410`.

## Rate limits

Creating links is limited per API key (or per IP when auth is off), 100 a
minute by default; a batch counts each link. Responses carry
`RateLimit-Limit`, `RateLimit-Remaining` and `RateLimit-Reset` (seconds). Over
the limit you get `429` with `Retry-After`.

## Errors

```json
{"error": {"code": "validation_failed", "message": "must use http or https", "field": "url"}}
```

`field` is only there for validation errors.

| Status | Code | When |
| --- | --- | --- |
| 400 | `bad_request` | bad JSON, unknown fields or query parameters |
| 401 | `unauthorized` | missing or wrong API key |
| 404 | `not_found` | no such link, or not yours |
| 409 | `alias_taken` | alias already used |
| 409 | `request_in_progress` | same `Idempotency-Key` still running |
| 410 | `expired` | link expired |
| 410 | `link_disabled` | an admin disabled the link |
| 413 | `bad_request` | body over 16 KB (512 KB for a batch) |
| 415 | `bad_request` | `Content-Type` isn't `application/json` |
| 422 | `validation_failed` | valid JSON, but not allowed |
| 422 | `idempotency_key_reused` | same key, different body |
| 429 | `rate_limited` | too many requests |
| 500 | `internal_error` | a bug on our side |
| 503 | `unavailable` | couldn't check the `Idempotency-Key`; retry |

## Health checks

`/healthz` is `200` while the process runs. `/readyz` also checks PostgreSQL
and Redis and returns `503` when one is down:

```json
{"status": "degraded", "checks": {"postgres": "ok", "redis": "unavailable"}}
```
