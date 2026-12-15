# url-shortener

A URL shortening service written in Go.

## Running locally

```sh
make run
```

The server listens on `:8080` by default.

- `GET /healthz` liveness probe
- `GET /readyz` readiness probe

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
