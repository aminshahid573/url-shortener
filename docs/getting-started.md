# Getting started

## With Docker

```sh
docker compose up --build
```

This starts the API, the frontend, PostgreSQL and Redis.

| What | Where |
| --- | --- |
| Frontend | http://localhost:3000 |
| API | http://localhost:8080 |
| Admin panel | http://localhost:8081 |
| Metrics | http://localhost:9090/metrics |

Stop it with `docker compose down`. Add `-v` to delete the data too.

## Without Docker

Works on Linux, macOS and Windows. You need [Go 1.26 or newer](https://go.dev/dl/).

The quickest way keeps everything in memory, so it is gone when you stop the
server:

```sh
go run ./cmd/server
```

For the real thing, you also need PostgreSQL and Redis. Any recent version
works, and [Valkey](https://valkey.io) works in place of Redis. Install them
with your usual package manager or installer. If you have Docker, this is
quicker:

```sh
docker run -d --name shortener-db -p 5432:5432 \
  -e POSTGRES_USER=shortener -e POSTGRES_PASSWORD=shortener -e POSTGRES_DB=shortener \
  postgres:17-alpine
docker run -d --name shortener-redis -p 6379:6379 redis:8-alpine
```

If you installed PostgreSQL yourself, create the user and database:

```sh
psql -U postgres -c "CREATE USER shortener WITH PASSWORD 'shortener'"
psql -U postgres -c "CREATE DATABASE shortener OWNER shortener"
```

Then point the server at them and start it. Tables are created on the
first start.

```sh
export DATABASE_URL='postgres://shortener:shortener@localhost:5432/shortener?sslmode=disable'
export REDIS_URL='redis://localhost:6379/0'
go run ./cmd/server
```

On Windows PowerShell, set the variables with `$env:DATABASE_URL = '...'`
instead of `export`.

`.env.example` lists the other settings you may want; see
[configuration.md](configuration.md) for all of them.

### The frontend

You need [Node.js 22 or newer](https://nodejs.org). With the API running:

```sh
cd web
npm install
npm run dev
```

Open http://localhost:3000. It forwards API calls to `localhost:8080`; set
`API_URL` to use another address.

## API keys

Keys are only needed when authentication is on: `AUTH_ENABLED=true`, which is
the default in production. Keys are stored in PostgreSQL.

```sh
go run ./cmd/keyctl create -name laptop
# with Docker:
docker compose exec app /keyctl create -name laptop
```

The key is printed once. Paste it into the frontend's Settings page, or send
it as `Authorization: Bearer usk_...`. A key only sees the links it created.

`keyctl list` shows your keys and `keyctl revoke -id <id>` turns one off.

## Admin panel

The admin panel needs PostgreSQL. Create an account first. The password must
be at least 12 characters; type it and press Enter.

```sh
go run ./cmd/keyctl admin create -username shahid
# with Docker:
docker compose exec -it app /keyctl admin create -username shahid
```

Then sign in at http://localhost:8081. From there you can disable or delete
links, create and revoke API keys, and read the audit log.

Other commands: `keyctl admin list`, `keyctl admin passwd -username shahid`
and `keyctl admin delete -username shahid`.
