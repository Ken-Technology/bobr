---
test: none
---

# Install

This page runs bobr four ways: on your machine with `bobr up`, with Docker Compose from a release, as a release binary against a Postgres you run, or from source. It also shows how to check that a release you downloaded is the one the project built. bobr stores everything in Postgres 17, the only database it runs on.

To follow the other pages of these docs on the demo stack, you need Docker with Compose 2.24 or later, `make`, `curl` and `jq`. The [Quickstart](quickstart.md) brings the demo stack up. Every variable this page sets is described in [Configuration](run/configuration.md).

## Local start

`bobr up` runs bobr on your machine with one command. It needs the `bobr` binary, from a release archive or `make build`, and Docker. bobr runs in your own process, on `127.0.0.1` and `::1`, and its store, Postgres 17, runs in a Docker container that `bobr up` starts, reuses and stops, with the data in a Docker volume. On a new database it creates a project and its admin key, prints the key once and saves it as `bobr init` does. With `--fake` it also runs the fake vendor and registers an operation on it, so a first call needs no vendor account. Without Docker it exits 3: run `bobr serve` against a Postgres you run instead, as below.

```sh
bobr up --fake
```

It runs until you stop it with Ctrl-C. With every flag, a second local start next to the first:

```sh
bobr up --dir ~/bobr-two --port 8081 --project demo --no-open --json
```

`--dir` is the folder for its keys, lock file and ledger spill file (default `~/.bobr`, one local start per folder), `--port` the port it serves on (default `8080`), `--project` the project a new database gets (default `default`), `--no-open` leaves the browser closed, and `--json` prints the URL, the container, the volume and the admin key as JSON. [Observability](observability.md#local-start) has the rest: what it makes, how it stops, and how to move a local start to a server.

## Docker Compose from a release

You need Docker with Compose v2 and `openssl`. Each release has a `compose.yaml` that runs bobr and Postgres 17, with the bobr image pinned by digest. Download it into a new folder, write a `.env` next to it, and start both:

```sh
mkdir bobr && cd bobr
curl -fsSLO https://github.com/Ken-Technology/bobr/releases/latest/download/compose.yaml
umask 077
[ -e .env ] || { echo "BOBR_MASTER_KEY=$(openssl rand -base64 32)"; echo "POSTGRES_PASSWORD=$(openssl rand -hex 16)"; } > .env
docker compose up -d
```

The `.env` line runs only once: it never replaces a `.env` that exists. That matters, because a new `BOBR_MASTER_KEY` would make every vendor key bobr stores unreadable.

- `BOBR_MASTER_KEY` is 32 random bytes in base64. bobr seals the vendor keys, the secrets, the captures and the sign-in cookies with it. It is not in the database: back it up apart, or a database backup alone cannot be read ([Backup and restore](run/backup-and-restore.md)).
- `POSTGRES_PASSWORD` is the password of the `bobr` database user. Keep it to letters and digits, since it goes into a URL.

Create the first project. `bobr init` prints its admin key once, so keep it, and saves it in the container's home volume for the next commands:

```sh
docker compose exec bobr bobr init --project <name>
docker compose exec bobr bobr status --json
```

`bobr status --json` answers `"ready": true` once bobr serves the project. Open the app at `http://127.0.0.1:8080/` and sign in with the admin key.

Compose publishes bobr's port on `127.0.0.1` only, so only this machine reaches it until you put a proxy with TLS in front ([Security](run/security.md)). A `bobr` CLI on this machine reaches it at its default URL, `http://127.0.0.1:8080`, with the admin key in `BOBR_KEY`. Set `BOBR_PORT` in `.env` to use another host port, and `BOBR_URL=http://127.0.0.1:<port>` for the CLI, and run `docker compose up -d` again after any change to `.env`.

## A release binary and your own Postgres

You need a Postgres 17 database and a user that may create tables in it. Each release has one archive per system, named `bobr_<version>_<os>_<arch>.tar.gz`: `linux` and `darwin`, each on `amd64` and `arm64`. Each archive holds `bobr`, `fakevendor` (the fake vendor of the [Quickstart](quickstart.md)), `README.md`, `LICENSE`, `NOTICE` and `THIRD_PARTY_NOTICES`.

`bobr serve` runs the server. It needs `BOBR_DATABASE_URL` and `BOBR_MASTER_KEY`, and it listens on `:8080`, every interface, unless `BOBR_LISTEN` says otherwise:

```sh
export BOBR_DATABASE_URL='postgres://bobr:<password>@db.example.com:5432/bobr'
export BOBR_MASTER_KEY=<a key from: openssl rand -base64 32>   # keep it: a new one makes every stored vendor key unreadable
BOBR_LISTEN=127.0.0.1:8080 bobr serve
```

It creates its tables when it starts. For a try on your own machine, `deploy/compose.yaml` in the repo runs a Postgres 17 with the URL `postgres://bobr:bobr@127.0.0.1:5432/bobr?sslmode=disable`:

```sh
docker compose -f deploy/compose.yaml up -d
```

The same binary is the CLI. From your own machine, point it at the server with `BOBR_URL` (default `http://127.0.0.1:8080`) and create the first project:

```sh
export BOBR_URL=https://bobr.example.com
bobr init --project <name>
bobr status --json
```

`bobr init` saves the admin key in `$HOME/.config/bobr/config.json` for the next commands. When the server sets `BOBR_BOOTSTRAP_TOKEN`, `bobr init` needs the same variable in its own environment.

## From source

You need `git`, `make` and `curl` (or `wget`), but not Go: the Makefile installs the pinned Go toolchain into your home folder. The web app needs Node 24 and pnpm; without it, the binary serves a page that says the app is not built.

```sh
git clone https://github.com/Ken-Technology/bobr.git
cd bobr
make web          # builds the web app into web/static/app
make build        # builds bin/bobr, which embeds it, and bin/fakevendor
bin/bobr version  # prints "bobr dev"
```

From the same checkout, `compose.yaml` builds the bobr image, the web app included, and runs it next to Postgres 17. Write the same `.env` as for a release, then:

```sh
docker compose up -d --build
docker compose exec bobr bobr init --project <name>
```

## Verify a release

Every release has `checksums.txt`, with the SHA-256 of each archive and of `compose.yaml`. Check the files you downloaded:

```sh
sha256sum -c checksums.txt --ignore-missing
```

A release made while the repository is public also has a signed image and build attestations for the image, the archives and `compose.yaml`. Check them with [cosign](https://github.com/sigstore/cosign) and the [GitHub CLI](https://cli.github.com/):

```sh
cosign verify ghcr.io/ken-technology/bobr:<version> \
  --certificate-identity-regexp '^https://github\.com/Ken-Technology/bobr/\.github/workflows/release\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
gh attestation verify oci://ghcr.io/ken-technology/bobr:<version> -R Ken-Technology/bobr
gh attestation verify bobr_<version>_linux_amd64.tar.gz -R Ken-Technology/bobr
gh attestation verify compose.yaml -R Ken-Technology/bobr
```

## Next

- [Quickstart](quickstart.md): the demo stack, with a fake vendor and no vendor account.
- [Configuration](run/configuration.md): every `BOBR_*` variable and its default.
- [Upgrades and migrations](run/upgrades-and-migrations.md): move to a new release.
