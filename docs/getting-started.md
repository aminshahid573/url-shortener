# Getting started

There are three ways to run the service:

1. With Docker Compose. Everything is included.
2. With Go only. Data is kept in memory and lost when you stop the server.
3. With Go, PostgreSQL and Redis installed on your machine.

## With Docker Compose

```sh
make up
```

This starts the app, PostgreSQL and Redis.

- API: http://localhost:8080
- Admin panel: http://localhost:8081 (see [below](#admin-panel) for an account)
- Metrics: http://localhost:9090/metrics

Check that it is ready:

```sh
curl localhost:8080/readyz
```

To also run Jaeger for traces (UI on http://localhost:16686):

```sh
TRACING_ENABLED=true docker compose --profile tracing up --build -d
```

Stop everything with `make down`.

## With Go only

```sh
make run
```

No database is needed. This is the fastest way to try the API, but links and
stats disappear when the server stops.

## With PostgreSQL and Redis

Install them. On Arch Linux:

```sh
sudo pacman -S go postgresql valkey
sudo -iu postgres initdb -D /var/lib/postgres/data
sudo systemctl enable --now postgresql valkey
```

Valkey is a drop-in replacement for Redis. Plain Redis works too.

Create a database:

```sh
sudo -iu postgres psql -c "CREATE USER shortener WITH PASSWORD 'shortener';"
sudo -iu postgres psql -c "CREATE DATABASE shortener OWNER shortener;"
```

Load the example settings and run:

```sh
cp .env.example .env
set -a; source .env; set +a
make run
```

The server does not read `.env` by itself, so run the `source` line in every
new terminal. Tables are created on first start.

## Your first requests

Create a link:

```sh
curl -X POST localhost:8080/api/v1/links \
  -H 'Content-Type: application/json' \
  -d '{"url": "https://go.dev"}'
```

```json
{
  "code": "aB3xY9k",
  "short_url": "http://localhost:8080/aB3xY9k",
  "url": "https://go.dev",
  "created_at": "2026-12-16T06:00:00Z"
}
```

Open the `short_url` in a browser, or:

```sh
curl -i localhost:8080/aB3xY9k
```

See [api.md](api.md) for everything else.

## API keys

Authentication is off by default during development and on in production.
Turn it on with `AUTH_ENABLED=true`. It needs PostgreSQL, because keys are
stored there.

Create a key with `keyctl`:

```sh
# Docker Compose
docker compose run --rm --entrypoint /keyctl app create -name laptop

# Without Docker
go run ./cmd/keyctl create -name laptop
```

The key is printed once. Save it, it cannot be shown again.

Send it with every API request:

```sh
curl localhost:8080/api/v1/links \
  -H "Authorization: Bearer usk_..."
```

Other `keyctl` commands:

```sh
go run ./cmd/keyctl list
go run ./cmd/keyctl revoke -id <id>
```

A key only sees the links it created. Redirects never need a key.

## Admin panel

The admin panel shows totals and charts, lets you search links, disable or
delete abusive ones, manage API keys, and records every change in an audit
log. It listens on its own port, 8081 by default, and needs PostgreSQL.

Create an account. The password (12 characters or more) is read from the
first line of standard input, so it never shows up in your shell history or
the process list:

```sh
# Docker Compose
docker compose run --rm -T --entrypoint /keyctl app admin create -username shahid

# Without Docker
go run ./cmd/keyctl admin create -username shahid
```

Type the password and press Enter, then sign in at http://localhost:8081.

Other admin commands:

```sh
go run ./cmd/keyctl admin list
go run ./cmd/keyctl admin passwd -username shahid   # also signs out their sessions
go run ./cmd/keyctl admin delete -username shahid
```

Docker Compose binds the panel to localhost only. In Kubernetes it has no
Service or Ingress; reach it with
`kubectl -n url-shortener port-forward deploy/url-shortener 8081`.
