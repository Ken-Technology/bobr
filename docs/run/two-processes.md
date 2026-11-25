---
test: demo
---

# Two processes

This page runs two `bobr serve` processes on one database, behind a proxy, so one keeps serving while the other restarts or upgrades. It says what the two must share, what each needs of its own, and how they split the work that must run once.

## Why two

One process is enough for the load of most teams. A second one is for the moments the first is down: a restart, an upgrade, a crash. With a proxy in front that sends each request to a process that answers its health check, your apps keep calling bobr while one process is away.

## What the two share, and what each has of its own

| | Both | Each its own |
| -- | -- | -- |
| Database | the same `BOBR_DATABASE_URL` | |
| Master key | the same `BOBR_MASTER_KEY`, or one cannot open what the other sealed | |
| Listen address | | `BOBR_LISTEN`, or its own host or container |
| Ledger spill file | | `BOBR_LEDGER_SPILL` |
| Limits | | `BOBR_BODY_BUDGET`, `BOBR_BATCH_WORKERS` and the other limits count per process |

The spill file holds the call rows the ledger could not write to the database yet, and the process writes them later. Two processes on one spill path take turns through a lock file next to it, `<spill file>.lock`, and either one writes the rows the other left; still, give each its own path. The default path, `<user cache folder>/bobr/ledger-<port>.ndjson`, already differs by port on one host, but two containers both listen on port 8080 inside: give each its own home volume, as below.

## The health check

Point the proxy's health check at `GET /healthz`. It needs no key and does not read the database, so it says only that the process is up and serving HTTP:

```sh test
curl -fsS "$BOBR_URL/healthz"
```

```text output
{"ok":true,"sign_in":"key"}
```

The proxy sends each request to either process, and stops sending to one whose health check fails. `bobr status` reads the database too, but it needs a key, so keep it for people and monitoring, not for the proxy.

## A Compose example

This file runs two bobr services, `bobr-a` and `bobr-b`, next to one Postgres, with the `.env` of the release `compose.yaml` ([Install](../install.md)). Each publishes its port on `127.0.0.1`, and each has its own home volume, so each has its own spill file. Take the bobr and Postgres `image` lines from your release's `compose.yaml`, which pin each image by digest:

```yaml
name: bobr

services:
  bobr-a: &bobr
    image: ghcr.io/ken-technology/bobr:<version>
    restart: unless-stopped
    depends_on:
      postgres:
        condition: service_healthy
    ports:
      - "127.0.0.1:8081:8080"
    read_only: true
    tmpfs:
      - /tmp
    volumes:
      - bobr-a-home:/home/nonroot
    stop_grace_period: 170s
    environment:
      BOBR_DATABASE_URL: postgres://bobr:${POSTGRES_PASSWORD:?put it in .env}@postgres:5432/bobr?sslmode=disable
      BOBR_MASTER_KEY: ${BOBR_MASTER_KEY:?put it in .env}
      BOBR_LEDGER_SPILL: /home/nonroot/ledger-spill.ndjson

  bobr-b:
    <<: *bobr
    ports:
      - "127.0.0.1:8082:8080"
    volumes:
      - bobr-b-home:/home/nonroot

  postgres:
    image: postgres:17
    restart: unless-stopped
    environment:
      POSTGRES_USER: bobr
      POSTGRES_PASSWORD: ${POSTGRES_PASSWORD:?put it in .env}
      POSTGRES_DB: bobr
    volumes:
      - postgres-data:/var/lib/postgresql/data
    healthcheck:
      test: ["CMD", "pg_isready", "-U", "bobr", "-d", "bobr"]
      interval: 2s
      timeout: 5s
      retries: 30

volumes:
  bobr-a-home:
  bobr-b-home:
  postgres-data:
```

Put your proxy in front of `127.0.0.1:8081` and `127.0.0.1:8082`, with TLS ([Security](security.md)). To upgrade, change the `image` line, then recreate one service at a time, and wait until its health check answers before the next:

```sh
docker compose up -d --no-deps bobr-a
curl -fsS http://127.0.0.1:8081/healthz
docker compose up -d --no-deps bobr-b
```

## How the two work on one database

**Migrations run once.** Each process applies the migrations when it starts, under one database lock, so two that start together apply each migration once ([Upgrades and migrations](upgrades-and-migrations.md)).

**Registry changes reach both.** Each process holds the registry in memory and asks the database every 2 seconds whether a project's last change moved, and reloads the projects that changed. The process that made a change serves it at once; the other serves it within a few seconds. Keys work the same way: a key created or revoked on one process is known to the other within a few seconds.

**Background jobs run once a round.** bobr runs work in the background, such as the A/B reports and the alert checks. Each job that must run once takes a database lock named after it for each round, so only one process runs a round at a time; the other skips it. Each process still starts its own rounds, and a round checks in the database whether its work is due, so the work is not done twice. A job marked per-process runs in both, with no lock: work about the process itself, and the batch scheduler, where each process takes the batch jobs that are due with a row lock and a lease of its own, so no two take the same one.

**Locks need a real session.** The migration lock and the job locks are Postgres advisory locks, which belong to the database session that took them. Connect each process directly to Postgres, or through a pooler in session mode. A pooler in transaction mode hands the session to other clients between transactions, and the locks then mean nothing.

## Stopping one

When one process stops, it closes its listener at once, so the proxy's health check fails and new requests go to the other. It lets its calls in flight finish, up to `BOBR_SHUTDOWN_TIMEOUT` (default `120s`), then writes its last ledger rows and exits. A call still running at the timeout is cut off and still leaves its ledger row. [Upgrades and migrations](upgrades-and-migrations.md#stopping-waits-for-calls-in-flight) has the timings and the `stop_grace_period` to match.

## Next

- [Upgrades and migrations](upgrades-and-migrations.md): upgrade one process at a time.
- [Configuration](configuration.md): every variable each process reads.
- [Troubleshooting](troubleshooting.md): when one process does not come up.
