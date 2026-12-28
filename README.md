# Smart Campaign Composer

A marketer describes a campaign, reviews the audience and drafts, approves once and follows delivery. Only synthetic customers and a mock provider are used.

**Current state:** infrastructure foundation only. The page shows backend readiness. Campaign generation, approval and delivery are not implemented yet.

## Run

Requires Docker with Compose 2.24.4 or later. No `.env` file, API key or local runtime is needed.

```sh
docker compose up --build
```

Open <http://localhost:8088>. If that port is taken, copy `.env.example` to `.env` and change `WEB_PORT`.

`docker compose down` stops the stack and keeps its data. Adding `-v` also deletes the database volume.

## Test

```sh
make test
```

This builds a separate `smart-campaign-test` project with an in-memory database and no published ports, runs the checks in a container, removes the project and exits non-zero on failure.

Without Make, for example on Windows, run these in order. The third command's exit code is the test result. The last command must succeed too.

```sh
docker compose -p smart-campaign-test -f compose.yaml -f compose.test.yaml down -v --remove-orphans
docker compose -p smart-campaign-test -f compose.yaml -f compose.test.yaml build
docker compose -p smart-campaign-test -f compose.yaml -f compose.test.yaml run --rm test
docker compose -p smart-campaign-test -f compose.yaml -f compose.test.yaml down -v --remove-orphans
```

## Services

| Service | Role |
| --- | --- |
| `web` | Vue 3 app served by nginx, which forwards `/api/*` to the API. The only published port. |
| `api` | Go HTTP API. `/healthz` reports the process, `/readyz` also checks the database. |
| `worker` | Go process that connects to PostgreSQL. It does not process deliveries yet. |
| `mock-provider` | Stand-in for the SMS and email provider. Health endpoint only. |
| `migrate` | Applies migrations and seed data on each start, then exits. |
| `postgres` | PostgreSQL 17 with a named volume. |

The seed contains the six fixtures from [PLAN.md](PLAN.md), with timestamps relative to the fixed instant 2026-12-28 09:00 UTC. Existing rows are never overwritten.

See [DECISIONS.md](DECISIONS.md) for design choices and [REQUIREMENTS.md](REQUIREMENTS.md) for the checklist.

## Limitations

- The automated tests check the page over HTTP. They do not run a browser yet.
- Database credentials are fixed for local use. PostgreSQL is not published to the host.
