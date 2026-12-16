---
test: demo
---

# Backup and restore

This page says what to back up so you can bring bobr back on another machine: the Postgres database, the master key, which is not in the database, and the bobr home volume. It shows a database backup and restore with `pg_dump` and `pg_restore`, and how to keep the registry alone as a file you can apply again.

## What to keep

| What | Holds | Without it |
| -- | -- | -- |
| The Postgres database | the registry and its change history, the keys (hashed), the sealed vendor keys and secrets, the ledger, the captures | nothing is left |
| `BOBR_MASTER_KEY` | the key that seals the vendor keys, the secrets, the captures and the sign-in cookies | a restored database runs, but no stored vendor key, secret or capture can be read again, and everyone signed in must sign in again |
| The bobr home volume | the config file `bobr init` wrote, with the admin key it saved, and the ledger's spill file | the spill file's call rows, if it held any |

`BOBR_MASTER_KEY` is not in the database, and the database alone is useless without it for anything sealed. Back it up apart from the database, somewhere a person can reach it, such as your password manager: under Compose it is the line in `.env`. A new master key cannot open what the old one sealed.

The spill file holds call rows only while the database could not take them, and bobr writes them to the database on its next start. Under Compose, the home volume is `bobr_bobr-home` and the database volume is `bobr_postgres-data` (another project name replaces `bobr`).

## Back up the database

`pg_dump` takes a consistent copy of the database while bobr runs. Under Compose, run it in the `postgres` container. `-T` keeps the dump's bytes as they are, and `-Fc` writes Postgres's compressed custom format:

```sh
docker compose exec -T postgres pg_dump -U bobr -d bobr -Fc > bobr-$(date +%F).dump
```

A call that runs during the dump may leave its ledger row after the copy was taken. For a copy with every row, stop bobr first, so the ledger writes its last rows, and start it after:

```sh
docker compose stop bobr
docker compose exec -T postgres pg_dump -U bobr -d bobr -Fc > bobr-$(date +%F).dump
docker compose start bobr
```

To keep the home volume too, copy it out of the container:

```sh
docker compose cp bobr:/home/nonroot ./bobr-home-backup
```

With your own Postgres, run `pg_dump` against it with the same flags and the connection of `BOBR_DATABASE_URL`.

## Restore the database

Restore into an empty database, then start bobr on it with the same `BOBR_MASTER_KEY`. On a new machine with Compose, put the old `.env` next to `compose.yaml` (the master key must be the old one; `POSTGRES_PASSWORD` may be new), start Postgres alone, restore, then start bobr:

```sh
docker compose up -d --wait postgres
docker compose exec -T postgres pg_restore -U bobr -d bobr --no-owner --single-transaction --exit-on-error < bobr-2026-01-31.dump
docker compose up -d
docker compose exec -e BOBR_KEY="<your admin key>" bobr bobr status --json   # "ready": true
```

A new Postgres volume starts with an empty `bobr` database, which is what `pg_restore` needs. `--wait` returns once Postgres answers its health check, since a new volume takes a few seconds to set up. `--single-transaction` and `--exit-on-error` restore all of the dump or nothing, so a failed restore leaves the database empty to try again, and you start bobr only after it succeeds. bobr applies any migration the restored database lacks when it starts, so a dump from an older release restores into a newer one ([Upgrades and migrations](upgrades-and-migrations.md)).

A plain SQL dump works too: `docker compose exec -T postgres pg_dump -U bobr -d bobr > bobr.sql` to take it, and `docker compose exec -T postgres psql -U bobr -d bobr --single-transaction -v ON_ERROR_STOP=1 < bobr.sql` to restore it into an empty database.

The keys you had work again after the restore, since they are in the database. The CLI's config file, with the admin key `bobr init` saved, is in the home volume, which is empty on a new machine: pass your admin key in `BOBR_KEY`, as the last line above does.

## The registry alone, as a file

`bobr export` writes the whole registry of your project as YAML, one document per object: the settings, vendors, models, groups, operations, overrides and the rest. It is the config, not the data: it holds no ledger rows, no keys, no secrets and no captures. A vendor names its key only by the secret's name, `key_ref`. Keep the file in git, or use it to copy a project's config to another bobr. The app's Settings > Export downloads the same file.

```sh test
dir=$(mktemp -d)
bobr export > "$dir/registry.yaml"
grep -A 4 '^name: fake-a' "$dir/registry.yaml"
```

```text output
name: fake-a
spec:
  adapter: openai
  base_url: <any>
  key_ref: fake-a
```

`bobr apply` writes the file back, in one transaction: each object that differs from the file is written, and each write is an audited change, with your note when you give one. Run it with `--dry-run` first, which shows the changes and writes nothing. Right after the export, the file and the registry match:

```sh test
bobr apply "$dir/registry.yaml" --dry-run --note "docs: restore check"
```

```text output
no changes
```

`apply` leaves alone the objects the file does not name. With `--prune`, it deletes them too, so the registry ends up exactly as the file says. Add an operation the file does not name, and a dry run with `--prune` shows it would go:

```sh test
bobr op add support.reply --group support --model small-1 --note "docs: an operation the file does not name"
bobr apply "$dir/registry.yaml" --prune --dry-run --note "docs: restore check"
```

```text output
operation support.reply is now version 1 (change <any>)
would delete operation support.reply
...
dry run: nothing was written
```

Run the same command without `--dry-run` to apply it. A `change` key may apply a file whose changes need no admin. A file that changes a kind only an admin writes, such as a vendor or the settings, or that changes `sensitive` or a capture setting, needs an `admin` key: bobr checks every change of the file before it writes any.

On a new bobr, the file brings back the registry but not the vendor keys: set each one again with `bobr vendor key set <vendor> --value -`, and each other secret with `bobr secret set` ([Security](security.md)).

## Next

- [Upgrades and migrations](upgrades-and-migrations.md): back up first, then upgrade.
- [The registry in git](../recipes/the-registry-in-git.md): keep the exported file in git and apply it from CI.
- [Security](security.md): the master key, the keys and the secrets.
