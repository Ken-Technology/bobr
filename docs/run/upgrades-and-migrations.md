---
test: demo
---

# Upgrades and migrations

This page moves bobr to a new release, under Docker Compose or as a binary, and explains what happens to the database when the new version starts: bobr applies its own migrations at start, forward only, once each. It also says what to do before an upgrade and how a stop waits for the calls in flight.

## Before you upgrade

1. **Back up.** Take a database backup and make sure you hold `BOBR_MASTER_KEY` ([Backup and restore](backup-and-restore.md)). Migrations only go forward, so the backup is how you go back.
2. **Read the release notes** of every release between yours and the new one, on the [releases page](https://github.com/Ken-Technology/bobr/releases).
3. **Check the release** you download ([Install](../install.md#verify-a-release)).
4. **Fix the objects the new release no longer loads**, listed in the next section.

## Stored objects a release stops loading

A release can refuse a registry object an older release stored. bobr then leaves the object out when it loads the project, lists it under `skipped_objects` in `bobr status --json` and names it in its log ([Troubleshooting](troubleshooting.md)). Two changes do this:

- **An override whose tenant or entity has a space at either end.** A call trims `X-Bobr-Tenant` and `X-Bobr-Entity`, so such an override never matched a call, and a write now refuses one. A stored one loads as skipped, and while an override is skipped bobr treats every call of the project as [sensitive](../concepts/capture-and-sensitive-calls.md#sensitive-operations), since the override it cannot read might turn capture off. That lasts until `bobr override delete <name>` removes it; add it again without the spaces if you still want it.
- **An operation with a variant weight over 1,000,000.** A variant's weight is now at most 1,000,000, so the sum of an operation's weights cannot wrap around. A stored operation with a larger weight no longer loads, and calls that name it are refused. Lower its weights before you upgrade with `bobr variant set <op> <name> --weight <n>`: a variant's share is its weight over the sum, so dividing every weight by the same number keeps the split.

A stored value a release narrows can be set within range at upgrade instead, so the object keeps loading:

- **`tests.output_days` below 0 or above 36500** (v0.2.8). It is now 0 to 36500 days, as `tests.imported_output_days` is: a value past the database's time range made every eval result write of the project fail. Migration 0504 sets a stored value out of range to what it meant: below 0 meant the default, 90 days, so it removes the key, which means the same; above 36500 becomes 36500, since both keep an output more than 100 years. Each project it changes gets a new settings version, with a change by actor `migration` in its history, and its settings keep loading, defaults and members included. From then on a write that sets a value out of range answers 400, and the database refuses one from a process of v0.2.7 or older during a rolling upgrade: that write fails and stores nothing. The migration fixes the database, not a registry file you keep in git ([The registry in git](../recipes/the-registry-in-git.md)), and `bobr apply` writes a file in one transaction, so a file that still holds the old value is refused whole, with every other change in it. After upgrading, run `bobr export`, or set `tests.output_days` within 0-36500 in a registry file kept in git, before the next `bobr apply`.

A bound a release lowers for writes only leaves a stored value as it is:

- **A route entry's `retry_ms` above 240000, or from 1 to 5000.** v0.2.10 took 0 to one hour. A write now takes 0, or 5001 to 240000 ([retries](../concepts/models-vendors-and-routes.md#retry-a-vendor-through-a-short-outage)): no retry starts with 5 seconds or less of the budget left, so a smaller one makes no retry, and the 4 minutes keep a call with no deadline from retrying into a proxy's common 300-second timeout. The bounds refuse only a value a write changes: a model stored with such a value keeps loading, and every write that carries the entry's stored value unchanged goes through, the catalog's price updates, a person's edit and `bobr apply` alike. A call runs the stored value as this release reads it: 4 minutes at most of retries in all, since they now bound every retry of a call, and no retry for 5000 or less, where v0.2.10 made a few short ones. To keep those retries, set the entry's `retry_ms` to 0 (two short retries) or within 5001-240000.

## Upgrade with Docker Compose

Download the new release's `compose.yaml` over the old one, in the folder that holds your `.env`, and start it again:

```sh
curl -fsSLO https://github.com/Ken-Technology/bobr/releases/latest/download/compose.yaml
docker compose up -d
```

Compose pulls the image the new file pins by digest, stops the old container and starts the new one. Your `.env` and the two volumes stay as they are. To move to one release and not the latest, download `https://github.com/Ken-Technology/bobr/releases/download/v<version>/compose.yaml` instead.

From a checkout, pull the new code and rebuild: `docker compose up -d --build`.

## Upgrade the binary

Stop `bobr serve`, put the new binary from the release archive in place of the old one, and start it again with the same environment. With [two processes](two-processes.md) on one database, upgrade them one at a time, so the other keeps serving.

A process of v0.2.5 or older ignores a [batch](../batch.md) row's own `privacy` when it plans and runs the job's rows, so on sync it could call a vendor that does not meet the requirement. bobr guards this: while any process whose heartbeat it saw in the last 30 seconds reports a release of v0.2.5 or older, a job create, a row add and a file upload whose rows carry `privacy` answer 409 `conflict` and store nothing, with a message that says to retry once every process is upgraded. Rows without `privacy` go in as before. A process that reports no release version, such as `dev` from a build that sets none, is not counted, so upgrade such a process before you send rows with `privacy`. Migration 1022 also makes the database refuse an older process's plan of such a row onto flex or batch.

From v0.2.8, an [eval import](../evals.md#import) keeps its outputs unless the project sets `tests.imported_output_days` or `tests.output_days`, and migration 0503 clears the old expiry of the imports stored before it. An import that a process of v0.2.7 or older writes while another process already runs v0.2.8 still gets the old expiry, the import plus `tests.output_days` (default 90), and is deleted then. Once every process runs v0.2.8, run this once to clear that expiry where v0.2.8 would have stored none. It touches only imports written since 0503 ran, in projects that set neither setting or set `tests.imported_output_days` to 0:

```sql
UPDATE eval_results SET output_expires_at = NULL
WHERE output_expires_at IS NOT NULL AND output IS NOT NULL
  AND run_id IN (SELECT id FROM eval_runs WHERE kind = 'import')
  AND created_at >= (SELECT applied_at - interval '1 hour' FROM schema_migrations WHERE version = 503)
  AND NOT EXISTS (
    SELECT 1 FROM registry_objects o
    WHERE o.project = eval_results.project AND o.kind = 'settings' AND o.name = 'project' AND NOT o.deleted
      AND COALESCE(o.spec #> '{tests,imported_output_days}', o.spec #> '{tests,output_days}') > '0');
```

Under Docker Compose, pipe it to `docker compose exec -T postgres psql -U bobr -d bobr`.

If a build from the source ran 0503 on your database in the hours before v0.2.8, it ran 0503's first form, which also cleared the expiry of imports in projects that set `tests.output_days`. Migration 0505 gives those imports the import plus `tests.output_days` again; on a database upgraded from a release it changes nothing.

## keep_attributes and older processes

v0.2.10 adds `observability.traces.keep_attributes` to a project's settings ([Traces](../traces.md#the-capture-off-allowlist)). A process of v0.2.9 or older cannot read a settings object that holds it: it skips the project's whole settings object, lists it under `skipped_objects`, and runs the project without its settings. It then treats every call as [sensitive](../concepts/capture-and-sensitive-calls.md#sensitive-operations), so it keeps no capture and serves no cached response, and it loses every other project setting too (the default model and vendors, the cache, members, `capture_days`, observability) until it is upgraded or the key is gone. So:

- During a rolling upgrade, set `keep_attributes` only once every process on the database runs v0.2.10 or later.
- Before you go back to v0.2.9 or older, remove it first, with `bobr traces settings --no-keep-attributes`, while a v0.2.10 process still runs.

v0.2.10 also adds migration 1103, a `capture_off` column on `spans`, and decides capture for a whole trace. A process of v0.2.9 or older keeps working on the migrated database, but neither reads nor writes the column: it decides capture for each span on its own, as v0.2.9 does, a span it stores reads as not capture off, and it writes a trace's text without checking whether the trace is capture off. So finish a rolling upgrade before you rely on capture off reaching every span and every text of a trace.

## Capture off at every write, after v0.2.10

The release after v0.2.10 checks capture off at every write of a trace's text ([Traces](../traces.md#privacy)). Migration 1105 adds the small table that check reads, `capture_off_traces`, one row per capture-off trace. It reads no row of `spans`, so it starts as fast on a large trace store as on an empty one:

- It adds two triggers on `spans` that record the capture-off traces of every span written from then on, the spans an older process writes included. Adding them locks `spans` against writes, not reads, until 1105 commits, a moment later. That lock waits for a write of `spans` already in progress, such as a long trace deletion, and the span writes that come after it wait behind it, so 1105 waits at most 5 seconds for it. When it times out, 1105 rolls back and `bobr serve` exits with an error that names `1105_capture_off_traces.sql` and says `lock timeout`. Start bobr again; under Docker Compose the container restarts by itself. Nothing of 1105 stays, and the next start applies it.
- The traces of the spans stored before the upgrade are recorded in the background. The job `observability.capture_off` reads the `spans` table in key order, 5,000 rows at a time, for up to 5 seconds every 5 seconds. Until it is done, a check also reads the trace's own spans, through their primary key, so capture off holds from the first start.

Migration 1104 does nothing. A build from the source between v0.2.10 and the next release ran its first form, which built an index on `spans` and read the whole table to do it. That index stays where it was built: it holds only the capture-off spans, and it makes the checks cheap until the job has read the earlier spans.

During a rolling upgrade, a process of v0.2.10 keeps working on a database migrated to 1105, and the triggers record the capture-off traces of the spans it writes, so the new processes find them and the job cleans what those traces stored before. The triggers also take the lock of each trace a v0.2.10 process writes a span of, a lock it does not take itself, so that write and a cleanup or a [deletion](../traces.md#export-and-deletion) of the trace wait for each other, as the new processes' writes do:

- When a v0.2.10 process stores a span with capture on in a trace recorded capture off, or in one a new process is turning capture off at that moment, the trigger makes the trace's cleanup pending again, or the cleanup waits for that span. Either way the span is cleaned, with the text of the trace's spans and calls, including what that process stored of them.
- A capture-off span it stores while the trace is deleted records the trace again once the deletion ends, so the trace stays capture off.

But a v0.2.10 process writes a trace's text, a gateway call's, a media upload or a score's reason, without checking whether the trace is capture off, and two of its requests of one trace can miss each other's capture off. Such text is cleaned only when a later span with capture on makes the trace's cleanup pending again; otherwise it stays. A process of v0.2.9 or older does neither, as above. So finish a rolling upgrade before you rely on capture off holding at every write of a trace.

## Migrations

The database schema ships inside the binary, as numbered SQL migrations. Each time `bobr serve` starts, before it listens, it applies every migration the database does not list yet in its `schema_migrations` table:

- **In order**, by number, each one **in its own transaction** together with its row in `schema_migrations`. A migration that fails leaves nothing half done: its transaction rolls back, `bobr serve` exits with an error that names the file, and the migrations before it stay applied. Fix the cause and start bobr again; it goes on from that file.
- **Under one lock.** The whole run holds a Postgres advisory lock, so two processes that start together wait for each other and each migration runs once. The lock needs a real database session: a direct connection, or a pooler in session mode, not in transaction mode.
- **Forward only.** A migration is never edited after a release; a change to the schema is a new migration. There is no command that undoes one.

So there is no separate migrate step: starting the new version is the upgrade.

**An older binary on a newer database.** bobr does not check for this. It skips the migrations the database lists and ignores the rows for versions it does not know, so an older binary starts on a schema a newer bobr migrated, with nothing to say its code works with it. To go back to an older version, restore the backup you took before the upgrade, then start the older binary on it.

## Check the new version

After the upgrade, ask the server which version it runs. `"ready": true` says it reads its database and serves your project:

```sh test
bobr status --json | jq '{ready, version}'
```

```text output
{
  "ready": true,
  "version": "<any>"
}
```

`bobr version` prints the version of the CLI you run it with, which you upgrade apart from the server:

```sh test
bobr version
```

```text output
bobr <any>
```

## Stopping waits for calls in flight

A stop (`docker compose stop`, a restart, an upgrade, or `SIGTERM` or `SIGINT` to `bobr serve`) does not cut calls off at once:

1. bobr stops taking new requests and waits for the calls in flight and the open [realtime sockets](../realtime.md#when-bobr-stops), up to `BOBR_SHUTDOWN_TIMEOUT` (default `120s`; `5m` suits long streams and voice calls). A call still running then is cut off, a socket still open is closed with 1001, and each still records its ledger row.
2. Then it takes up to 40 seconds more: up to 10 for the background jobs and the last requests, then up to 10 each for the capture writer, the ledger and the closers. The ledger writes its last rows, or puts them in its spill file for the next start.

Docker kills the container at `stop_grace_period`, which the release `compose.yaml` sets to `170s`: the default `120s` plus those 40 seconds plus 10 to spare. When you raise `BOBR_SHUTDOWN_TIMEOUT` in `.env`, raise `stop_grace_period` too, to at least 40 seconds above it. Set it in a `compose.override.yaml` next to `compose.yaml`, not in `compose.yaml` itself: Compose reads the override file on every command, and an upgrade that downloads a new `compose.yaml` leaves it in place. For `BOBR_SHUTDOWN_TIMEOUT=5m`:

```yaml
services:
  bobr:
    stop_grace_period: 6m
```

A service manager that runs the binary needs the same margin before it kills the process.

## Next

- [Backup and restore](backup-and-restore.md): what to back up before an upgrade.
- [Two processes](two-processes.md): keep serving while one process restarts.
- [Troubleshooting](troubleshooting.md): when bobr does not come back up.
