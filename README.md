# url-shortener

[![CI](https://github.com/aminshahid573/url-shortener/actions/workflows/ci.yml/badge.svg)](https://github.com/aminshahid573/url-shortener/actions/workflows/ci.yml)

A URL shortener with a Go API, a small web frontend and an admin panel. Links
live in PostgreSQL; Redis handles caching and click tracking.

What it does:

- short links with random codes or your own alias, optional expiry
- split links that send visitors to different URLs, for A/B tests
- stats per day, referrer, device and variant, and unique visitors without
  storing IP addresses
- API keys, rate limits, batch create, QR codes
- an admin panel to take down abusive links and manage keys

## Run it

With Docker:

```sh
git clone https://github.com/aminshahid573/url-shortener.git
cd url-shortener
docker compose up --build
```

- Frontend: http://localhost:3000
- API: http://localhost:8080
- Admin panel: http://localhost:8081 (create an account first, see
  [getting started](docs/getting-started.md#admin-panel))

Or try the API from a terminal:

```sh
curl -X POST localhost:8080/api/v1/links \
  -H 'Content-Type: application/json' \
  -d '{"url": "https://go.dev", "alias": "golang"}'

curl -i localhost:8080/golang
curl localhost:8080/api/v1/links/golang/stats
```

To run it without Docker, see [getting started](docs/getting-started.md).

## Docs

- [Getting started](docs/getting-started.md): running locally, API keys, admin accounts
- [API](docs/api.md)
- [Configuration](docs/configuration.md)
- [How it works](docs/architecture.md)
- [Deployment](docs/deployment.md): Kubernetes, AWS, Argo CD, releases
- [Operations](docs/operations.md): metrics, alerts, troubleshooting
- [Development](docs/development.md): tests, the frontend, CI

## Layout

```
cmd/          server and keyctl (API keys and admin accounts)
internal/     the Go code
web/          the frontend (React, TypeScript)
api/          OpenAPI spec
deploy/       Kubernetes, Argo CD and Terraform
test/e2e/     end-to-end test on a kind cluster
loadtest/     k6 scripts
```
