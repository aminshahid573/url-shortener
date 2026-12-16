# Development

## Setup

You need Go 1.26 or newer. Docker is optional, but handy for running
PostgreSQL and Redis.

```sh
git clone https://github.com/aminshahid573/url-shortener.git
cd url-shortener
make run
```

See [architecture.md](architecture.md#code-layout) for how the code is
organized.

## Make targets

| Command | What it does |
| --- | --- |
| `make run` | Run the server with readable logs |
| `make build` | Build `server` and `keyctl` into `bin/` |
| `make test` | Run all tests with the race detector |
| `make cover` | Run tests and print total coverage |
| `make lint` | Run golangci-lint |
| `make fmt` | Format the code |
| `make bench` | Run benchmarks |
| `make fuzz` | Run every fuzz test (30 seconds each by default) |
| `make up` / `make down` | Start or stop the Docker Compose stack |
| `make k8s` | Check the Kubernetes manifests |
| `make load` / `make spike` | Run the k6 load tests |

## Tests

```sh
make test
```

Tests that need PostgreSQL or Redis are skipped unless you point them at
real ones:

```sh
TEST_DATABASE_URL='postgres://shortener:shortener@localhost:5432/shortener_test?sslmode=disable' \
TEST_REDIS_URL='redis://localhost:6379/15' \
make test
```

Use a separate database and Redis index. The PostgreSQL tests create and
drop their own schema, and the Redis tests use random key prefixes, so tests
can run in parallel and leave nothing behind.

## Fuzzing

Go's built-in fuzzer is used on code that handles untrusted input:

- URL normalization and alias checks
- client IP detection from `X-Forwarded-For`
- the `Authorization` header and API key checks
- the create link request body

```sh
make fuzz                 # every target, 30 seconds each
FUZZTIME=5m make fuzz     # longer
go test ./internal/shortener -run '^$' -fuzz FuzzNormalizeURL   # one target
```

When the fuzzer finds a failing input, it saves it under `testdata/fuzz`.
Commit that file: it then runs as a normal test forever after.

## Benchmarks

```sh
make bench
```

Results on a 2-core cloud VM with in-memory storage, measured before the
upgrade to Go 1.26:

| Benchmark | Time | Allocations |
| --- | --- | --- |
| Redirect through the full router | 7.7 µs | 39 |
| Create a link | 11.7 µs | 62 |
| Stats for a link with 10,000 clicks | 20 µs | 82 |
| Rate limit check | 136 ns | 0 |
| Queue a click | 130 ns | 0 |
| Check an API key | 172 ns | 1 |

## Load tests

The `loadtest` folder has [k6](https://k6.io) scripts. Run them against a
running instance. CI runs `load.js` briefly as part of the end-to-end test.

```sh
make load     # redirects, creates and stats reads together
make spike    # one link suddenly getting 5000 requests per second
```

Settings come from environment variables:

```sh
BASE_URL=https://staging.example.com API_KEY=usk_... REDIRECT_RPS=3000 make load
```

`make load` fails if more than 1% of requests fail or p95 redirect latency
goes over 25ms. Raise `RATE_LIMIT_REQUESTS` on the server first, or most
creates will get `429`.

## End-to-end test

`test/e2e` deploys the dev overlay to a Kubernetes cluster with a locally
built image, then drives the real API. To run it yourself with
[kind](https://kind.sigs.k8s.io):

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

`smoke.sh` needs `curl` and `jq`, and also works against any running
instance with authentication off.

## Adding a database migration

Add a file to `internal/storage/postgres/migrations` named with the next
number, like `0011_add_something.sql`. It runs on the next start. Keep
migrations backward compatible, so the old version still works during a
rolling update.

The `clicks` table is partitioned. A column added to it reaches every
partition, but also add it to `clickColumns` in `partitions.go`, which lists
the columns moved out of the default partition.

## Changing the API

Update [`api/openapi.yaml`](../api/openapi.yaml) together with the code. A
test fails if a route exists in the router but not in the document, or the
other way around.

Check the document with:

```sh
npx @redocly/cli lint api/openapi.yaml
```

## CI

Every push to `main` and every pull request runs:

| Job | What it checks |
| --- | --- |
| `test` | Tests with real PostgreSQL and Redis, on the Go version in `go.mod` and the latest Go |
| `lint` | golangci-lint |
| `fuzz` | Each fuzz test for 20 seconds |
| `vulncheck` | Known vulnerabilities in the code and dependencies |
| `docker` | Builds the image, checks it starts, scans it with Trivy |
| `openapi` | Lints the OpenAPI document |
| `kubernetes` | Validates every Kustomize overlay and the Argo CD manifests against their schemas |
| `e2e` | Deploys to a kind cluster, runs the smoke test and a 30 second load test |
| `terraform` | `terraform fmt` and `validate`, tflint with the AWS rules, Trivy misconfiguration scan |
| `goreleaser` | Checks the release config |

Dependabot opens pull requests every week for Go modules, GitHub Actions and
the Docker base image.

Pushing a `v*` tag runs the release workflow; see
[deployment.md](deployment.md#releases).
