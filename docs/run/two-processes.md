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

This file runs two bobr services, `bobr-a` and `bobr-b`, next to one Postgres, with the `.env` of the release `compose.yaml` ([Install](../install.md)). Each publishes its port on `127.0.0.1`, and each has its own home volume, so each has its own spill file. The `environment` block and the catalog mount are the release file's, so every line of your `.env` applies to both. `bobr-b` takes the environment from `bobr-a` through the YAML anchor, but its own `volumes:` replaces the list, so it names the catalog mount again. Take the bobr and Postgres `image` lines from your release's `compose.yaml`, which pin each image by digest:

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
      - ./catalog:/catalog:ro
    stop_grace_period: 170s
    environment:
      BOBR_DATABASE_URL: postgres://bobr:${POSTGRES_PASSWORD:?POSTGRES_PASSWORD is not set; put it in .env next to compose.yaml, see the README}@postgres:5432/bobr?sslmode=disable
      BOBR_MASTER_KEY: ${BOBR_MASTER_KEY:?BOBR_MASTER_KEY is not set; put it in .env next to compose.yaml, see the README}
      BOBR_LEDGER_SPILL: /home/nonroot/ledger-spill.ndjson
      # Optional. Empty means unset.
      BOBR_PUBLIC_URL: ${BOBR_PUBLIC_URL:-}
      BOBR_OIDC_ISSUER: ${BOBR_OIDC_ISSUER:-}
      BOBR_OIDC_CLIENT_ID: ${BOBR_OIDC_CLIENT_ID:-}
      BOBR_OIDC_CLIENT_SECRET: ${BOBR_OIDC_CLIENT_SECRET:-}
      BOBR_OIDC_ALLOWED_DOMAINS: ${BOBR_OIDC_ALLOWED_DOMAINS:-}
      BOBR_BOOTSTRAP_TOKEN: ${BOBR_BOOTSTRAP_TOKEN:-}
      BOBR_SHUTDOWN_TIMEOUT: ${BOBR_SHUTDOWN_TIMEOUT:-}
      BOBR_STREAM_IDLE_TIMEOUT: ${BOBR_STREAM_IDLE_TIMEOUT:-}
      BOBR_OUTBOUND_PRIVATE: ${BOBR_OUTBOUND_PRIVATE:-}
      BOBR_BODY_BUDGET: ${BOBR_BODY_BUDGET:-}
      BOBR_MEDIA_MAX_BYTES: ${BOBR_MEDIA_MAX_BYTES:-}
      BOBR_SPEECH_MAX_BYTES: ${BOBR_SPEECH_MAX_BYTES:-}
      BOBR_REALTIME_MAX_SOCKETS: ${BOBR_REALTIME_MAX_SOCKETS:-}
      BOBR_MEDIA_FETCH: ${BOBR_MEDIA_FETCH:-}
      BOBR_LOG_LEVEL: ${BOBR_LOG_LEVEL:-}
      BOBR_BATCH_TICK: ${BOBR_BATCH_TICK:-}
      BOBR_BATCH_WORKERS: ${BOBR_BATCH_WORKERS:-}
      BOBR_CATALOG_DIR: /catalog
      BOBR_CATALOG_OFFLINE: ${BOBR_CATALOG_OFFLINE:-}
      BOBR_CATALOG_ADMIN_PROJECT: ${BOBR_CATALOG_ADMIN_PROJECT:-}

  bobr-b:
    <<: *bobr
    ports:
      - "127.0.0.1:8082:8080"
    volumes:
      - bobr-b-home:/home/nonroot
      - ./catalog:/catalog:ro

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
until curl -fsS http://127.0.0.1:8081/healthz; do sleep 1; done
docker compose up -d --no-deps bobr-b
```

Until you recreate `bobr-b`, it runs the old version on the schema the new `bobr-a` migrated when it started. bobr does not check that the old code works with a newer schema ([Upgrades and migrations](upgrades-and-migrations.md#migrations)).

## How the two work on one database

**Migrations run once.** Each process applies the migrations when it starts, under one database lock, so two that start together apply each migration once ([Upgrades and migrations](upgrades-and-migrations.md)).

**Registry changes reach both.** Each process holds the registry in memory and asks the database every 2 seconds whether a project's last change moved, and reloads the projects that changed. The process that made a change serves it at once; the other serves it within a few seconds. A key created on one process works on the other within a few seconds too.

**A revoked key stops on both at once.** Each process holds the live keys in memory, and still checks a key it holds against the database on every request; a key it does not hold is refused with no lookup. The lookups run in batches: each process runs one query at a time, which looks up every key that the requests waiting for it send, up to 1,000 different keys, on an indexed column. A request only takes the answer of a query that started after it arrived: while one is in flight, the requests that arrive wait for the next, and a key past the 1,000 waits for the query after. So the database sees one key check query at a time from each process, however many keys call it, on connections each process keeps for its key checks beside its pool (at most 3, shared with the tenant key check below), so slow queries on a small pool do not hold it up. Once `bobr key revoke` answers, on either process, the key's next request gets 401 on both, however many keys and requests call them, as long as the database answers each query within a second, and the query that refused it drops the key from that process's memory. A request whose client hangs up while it waits for the query is refused, never let in from memory. A request already past the key check when the revoke lands, such as a streamed answer, runs to its end.

Only a failed query lets a held key in from memory. When a query fails, or the database does not answer it within a second, the requests waiting for it, and for the queries queued behind it, are served from memory, so a database outage does not take the API down, and the process logs a warning at most once a minute. For the next 2 seconds, one registry poll, it then skips the lookup of every key it holds and serves them from memory too, so while the database hangs, only the requests that reach it as a pause ends wait the second, not every request. A request that only waits long, behind a slow query, starts no pause. A key the process has found revoked, or dropped at a reload, stays refused, and a key it does not hold is still refused with no lookup. A process that has not loaded its keys yet answers 503 while it cannot reach the database. So during those 2 seconds, and in the requests a failed query answered from memory, a key revoked on the other process that this one has not found revoked yet still works on this one; the first query after the pause that answers refuses it.

**Each process writes when its keys were last used.** Each process notes, in memory, the API keys it accepts, and once a minute writes each key's latest use, keeping whichever time is later, so `bobr key list` shows a key's last use on either process. The first use a process sees of a key it writes at once. A process that stops loses up to its last minute of the others ([Projects and keys](../concepts/projects-and-keys.md#keys)).

**A revoked tenant key stops on both at once.** Each process holds the tenant keys ([Tenancy](../tenancy.md#tenant-keys)) in memory with the rest of the registry, and still checks a tenant key against the database before a call runs on it; a call on the operator's keys only makes no check. The checks run as the key check's do: in batches, one query at a time from each process, on an indexed column, on the same connections beside the pool, and a call only takes the answer of a query that started after it arrived. Once `bobr tenant-key revoke` answers, on either process, the next call on that key on both goes where it would go if the tenant had no key for that vendor: on the operator's key, or refused when the operation requires a tenant key. A key that `bobr tenant-key set` replaced stops the same way, and the next call on both runs on the new key, with its mode, never on the operator's key: the same query reads the new key, so no reload is needed. The query that found the key revoked drops it from that process's memory for good, with the new key in its place after a replace, and the process that answers the revoke or the replace does the same before it reloads, so a failed reload there does not bring the old key back. A call already running when the revoke lands sends no further attempt on the key once its process knows of the revoke: at once on the process that answered it, else at that process's next check of the key or its next poll. A `fallback` key then moves the call to the operator's entries, and an `exclusive` key ends it with a server error, since that tenant chose that its calls never run on the operator's key ([Tenancy](../tenancy.md#when-a-tenants-key-fails)).

When a tenant key check fails, or the database does not answer it within a second, the calls waiting for it run on the tenant keys the process holds, so a database outage does not stop calls, and the process logs a warning at most once a minute. For the next 2 seconds it then makes no tenant key check. A tenant key the process has found revoked, or dropped at a reload, is never used again, outage or not. So while the database does not answer, a tenant key revoked on the other process that this one has not found revoked yet still serves calls on this one; the first check that answers stops it. A replaced key never moves its tenant's calls to the operator's key: a reload that read the database before the replace and lands after this process found it keeps the new key in the old one's place, so the tenant's calls run on the new key, outage or not. A tenant key set for the first time reaches the other process at its next poll, as other registry changes do.

**Background jobs run once a round.** bobr runs work in the background, such as the A/B reports and the alert checks. Each job that must run once takes a database lock named after it for each round, so only one process runs a round at a time; the other skips it. Each process still starts its own rounds, and a round checks in the database whether its work is due, so the work is not done twice. A job marked per-process runs in both, with no lock: work about the process itself, and the batch scheduler, where each process takes the batch jobs that are due with a row lock and a lease of its own, so no two take the same one.

**Locks need a real session.** The migration lock and the job locks are Postgres advisory locks, which belong to the database session that took them. Connect each process directly to Postgres, or through a pooler in session mode. A pooler in transaction mode hands the session to other clients between transactions, and the locks then mean nothing.

## Stopping one

When one process stops, it closes its listener at once, so the proxy's health check fails and new requests, realtime sockets included, go to the other. It lets its calls in flight and its open realtime sockets finish, up to `BOBR_SHUTDOWN_TIMEOUT` (default `120s`), then writes its last ledger rows and exits. A call still running at the timeout is cut off and still leaves its ledger row; a socket still open is closed with 1001, leaves its row, and its client reconnects to the other process ([Realtime sockets](../realtime.md#when-bobr-stops)). [Upgrades and migrations](upgrades-and-migrations.md#stopping-waits-for-calls-in-flight) has the timings and the `stop_grace_period` to match.

## Next

- [Upgrades and migrations](upgrades-and-migrations.md): upgrade one process at a time.
- [Configuration](configuration.md): every variable each process reads.
- [Troubleshooting](troubleshooting.md): when one process does not come up.
