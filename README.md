# url-shortener

A URL shortening service written in Go.

## Running locally

```sh
make run
```

The server listens on `:8080` by default.

- `GET /healthz` liveness probe
- `GET /readyz` readiness probe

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
