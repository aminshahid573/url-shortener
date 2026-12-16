# Development

You need Go 1.26+, and Node.js 22+ for the frontend. Docker is handy but
optional. [getting-started.md](getting-started.md) shows how to run things.

## Go

| Command | |
| --- | --- |
| `make run` | run the server (`go run ./cmd/server`) |
| `make test` | all tests with the race detector |
| `make lint` | golangci-lint |
| `make fmt` | format the code |
| `make cover` | tests with a coverage total |
| `make bench` | benchmarks |
| `make fuzz` | every fuzz test, 30 seconds each |
| `make build` | `server` and `keyctl` into `bin/` |

No `make`, for example on Windows? The targets are short commands in the
`Makefile` that you can run directly.

Tests that need PostgreSQL or Redis are skipped unless you point them at
spare ones. They create their own schema and key prefixes and clean up after
themselves.

```sh
export TEST_DATABASE_URL='postgres://shortener:shortener@localhost:5432/shortener_test?sslmode=disable'
export TEST_REDIS_URL='redis://localhost:6379/15'
make test
```

The fuzz tests cover URL validation, client IP parsing, API key parsing and
the create request body. Inputs that once found bugs live in `testdata/fuzz`
and run with the normal tests.

## Frontend

```sh
cd web
npm install
npm run dev      # http://localhost:3000, forwards /api to localhost:8080
npm test         # Vitest and Testing Library
npm run lint     # typescript-eslint, strict
npm run format   # Prettier
npm run check    # everything CI runs
```

The code is in `web/src`: `api/` talks to the server, `pages/` are the
routes, `components/` the pieces, `lib/` small helpers. Styling is one plain
CSS file with a dark mode.

## Migrations

Add the next numbered file to `internal/storage/postgres/migrations`, like
`0011_something.sql`. Keep it backward compatible so the old version still
works during a rollout. If you add a column to `clicks`, also add it to
`clickColumns` in `partitions.go`.

## Changing the API

Change [`api/openapi.yaml`](../api/openapi.yaml) along with the code. A test
fails if the router and the spec disagree about which routes exist.

## End-to-end test

`test/e2e` deploys the dev overlay to a [kind](https://kind.sigs.k8s.io)
cluster and drives the real API:

```sh
docker build -t url-shortener:e2e .
kind create cluster --name e2e
kind load docker-image url-shortener:e2e --name e2e
kubectl apply -k test/e2e
kubectl -n url-shortener-dev rollout status deployment/url-shortener --timeout=5m
kubectl -n url-shortener-dev port-forward svc/url-shortener 8080:80 &
test/e2e/smoke.sh http://localhost:8080
test/e2e/load.sh url-shortener-dev
```

## Load tests

`loadtest/` has [k6](https://k6.io) scripts: `make load` mixes redirects,
creates and stats reads, and `make spike` sends 5,000 requests a second at
one link. Point them elsewhere with `BASE_URL` and `API_KEY`, and raise
`RATE_LIMIT_REQUESTS` on the server first.

## CI

Every push and pull request runs:

| Job | |
| --- | --- |
| `test` | Go tests against real PostgreSQL and Redis, on two Go versions |
| `lint` | golangci-lint |
| `fuzz` | each fuzz test for 20 seconds |
| `vulncheck` | known vulnerabilities in Go dependencies |
| `web` | frontend lint, format, tests, build and image |
| `docker` | server image build, smoke run and Trivy scan |
| `openapi` | lints the OpenAPI spec |
| `kubernetes` | validates the Kustomize overlays and Argo CD manifests |
| `e2e` | deploys to kind, runs the smoke test and a 30 second load test |
| `terraform` | fmt, validate, tflint and a Trivy scan |
| `goreleaser` | checks the release config |

Dependabot sends weekly updates for Go modules, npm packages, GitHub Actions
and base images. Tagging `v*` runs the release, see
[deployment.md](deployment.md#releases).
