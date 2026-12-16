# url-shortener

[![CI](https://github.com/aminshahid573/url-shortener/actions/workflows/ci.yml/badge.svg)](https://github.com/aminshahid573/url-shortener/actions/workflows/ci.yml)

A URL shortener written in Go. It stores links in PostgreSQL, uses Redis for
caching and click tracking, and runs on Docker or Kubernetes.

- Short links with random codes or custom aliases, optional expiry
- Split links that divide traffic between destinations for A/B tests
- Click stats per day, referrer, device and variant, plus unique visitors
  counted without storing IP addresses (bots are ignored)
- API keys, rate limiting and safe retries with `Idempotency-Key`
- Batch create, QR codes, cursor pagination
- Admin panel for moderation, API keys and an audit log
- Prometheus metrics, OpenTelemetry tracing, structured logs
- Terraform for AWS, Kubernetes manifests and Argo CD applications

## Quick start

You need Docker.

```sh
git clone https://github.com/aminshahid573/url-shortener.git
cd url-shortener
make up
```

Create a link and follow it:

```sh
curl -X POST localhost:8080/api/v1/links \
  -H 'Content-Type: application/json' \
  -d '{"url": "https://go.dev", "alias": "golang"}'

curl -i localhost:8080/golang
```

See its stats:

```sh
curl localhost:8080/api/v1/links/golang/stats
```

Stop it with `make down`.

## Docs

- [Getting started](docs/getting-started.md): run it with or without Docker, create API keys
- [API](docs/api.md): every endpoint with examples
- [Configuration](docs/configuration.md): all environment variables
- [Architecture](docs/architecture.md): how it works and why
- [Deployment](docs/deployment.md): Docker, Kubernetes, AWS, Argo CD and releases
- [Operations](docs/operations.md): metrics, alerts, tracing and troubleshooting
- [Development](docs/development.md): tests, fuzzing, benchmarks and CI

The API is also described in [`api/openapi.yaml`](api/openapi.yaml).

## Development

Requires Go 1.26 or newer.

```sh
make run     # run with in-memory storage
make test    # run the tests
make lint    # run golangci-lint
```

More in [docs/development.md](docs/development.md).
