# bobr

bobr is an open-source, self-hosted control plane for AI calls, written in Go. Every AI call from your apps goes through one gateway. A registry says which model each named operation runs, with variants for A/B tests, and each model carries a route: ordered tiers of vendors with weights, limits and fallback rules. A ledger records one row per vendor attempt, so you can see what every call cost and why it went where it did. Changes to the registry are audited and can be reverted.

**Status:** Pre-release: the first release is not tagged yet.

## Install

You need Docker with Compose v2 and `openssl`. Each release has a `compose.yaml` that runs bobr and Postgres 17, with the bobr image pinned by digest:

```sh
mkdir bobr && cd bobr
curl -fsSLO https://github.com/Ken-Technology/bobr/releases/latest/download/compose.yaml
umask 077
[ -e .env ] || { echo "BOBR_MASTER_KEY=$(openssl rand -base64 32)"; echo "POSTGRES_PASSWORD=$(openssl rand -hex 16)"; } > .env
docker compose up -d
docker compose exec bobr bobr init --project demo   # prints the admin key once: keep it
docker compose exec bobr bobr status --json         # "ready": true
```

The line writes `.env` only once: a new master key would make every stored vendor key unreadable.

Then open the app at `http://127.0.0.1:8080/`. bobr listens on `127.0.0.1` only, so it is reachable from this machine until you put a proxy with TLS in front of it. Set `BOBR_PORT` in `.env` to use another host port.

### What `.env` holds

The two lines above are all bobr needs:

- `BOBR_MASTER_KEY` seals the vendor keys, the captures and the sign-in cookies bobr stores. **Back it up.** If you lose it, every stored vendor key and capture is lost with it: nothing can decrypt them.
- `POSTGRES_PASSWORD` is the password of the `bobr` database user. Keep it to letters and digits (it goes into a URL); `openssl rand -hex 16` makes one.

Optional lines, each empty or absent by default:

| Variable | Meaning |
| -- | -- |
| `BOBR_PORT` | The host port, default `8080`. |
| `BOBR_PUBLIC_URL` | The app's public URL, such as `https://bobr.example.com`. Needed for sign-in. |
| `BOBR_OIDC_ISSUER`, `BOBR_OIDC_CLIENT_ID`, `BOBR_OIDC_CLIENT_SECRET`, `BOBR_OIDC_ALLOWED_DOMAINS` | OpenID Connect sign-in, below. |
| `BOBR_BOOTSTRAP_TOKEN` | When set, creating a project needs it. `docker compose exec bobr bobr init` runs inside the container, which has it already; a `bobr init` from another machine needs it in its own environment. |
| `BOBR_SHUTDOWN_TIMEOUT` | How long a stop waits for the calls in flight, below. |
| `BOBR_STREAM_IDLE_TIMEOUT` | How long a streamed answer may go without a chunk from its vendor, such as `60s` (the default) or `2m`. |
| `BOBR_OUTBOUND_PRIVATE` | `allow` (default) or `deny`: whether vendor and webhook URLs may reach loopback and private addresses. |
| `BOBR_BODY_BUDGET` | The request bodies one process holds at once, such as `512MiB` (the default) or `2GiB`. |
| `BOBR_LOG_LEVEL` | `debug`, `info` (default), `warn` or `error`. |

After you change `.env`, run `docker compose up -d` again.

### Sign-in with OpenID Connect

Without it, the app signs in with an admin key. To let people sign in with your identity provider, register bobr there with the redirect URL `<BOBR_PUBLIC_URL>/auth/callback` (for example `https://bobr.example.com/auth/callback`), then add to `.env`:

```sh
BOBR_PUBLIC_URL=https://bobr.example.com
BOBR_OIDC_ISSUER=https://accounts.example.com
BOBR_OIDC_CLIENT_ID=<client id>
BOBR_OIDC_CLIENT_SECRET=<client secret>
BOBR_OIDC_ALLOWED_DOMAINS=example.com   # optional: the email domains that may sign in
```

`BOBR_PUBLIC_URL` must be an https URL with no path (http only on localhost) when sign-in is on: the sign-in cookies need it.

### Running it

- **Health.** The image has no shell and no HTTP client, so a health probe asks `GET /healthz` from outside the container, such as `curl -f http://127.0.0.1:8080/healthz`. It needs no key. Do not probe with `bobr status`: it needs a key and reads the database.
- **Stopping.** `docker compose stop` (or a restart or an upgrade) waits for the calls in flight before bobr closes the ledger, up to `BOBR_SHUTDOWN_TIMEOUT`: a Go duration such as `120s` (the default) or `5m` for long streams. Docker kills bobr at `stop_grace_period` in `compose.yaml`, `130s`; when you raise `BOBR_SHUTDOWN_TIMEOUT`, raise `stop_grace_period` above it.
- **Memory.** Give each bobr process `BOBR_BODY_BUDGET` (default 512 MiB) plus about 1 GiB.
- **Data.** Postgres keeps its data in the volume `bobr_postgres-data`. bobr runs on a read-only file system as a non-root user; its home, the volume `bobr_bobr-home`, holds the config file `bobr init` writes and the ledger's spill file, so no call row is lost on a restart.
- **Upgrading.** Download the new release's `compose.yaml` over the old one and run `docker compose up -d`. Migrations run when bobr starts.

### Verifying a release

Every release has `checksums.txt`, with the SHA-256 of each archive and of `compose.yaml`. Check the files you downloaded with:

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

### The binary

Each release also has `bobr_<version>_<os>_<arch>.tar.gz` for Linux and macOS, on amd64 and arm64. Use it as the CLI from your own machine: `bobr init` and `bobr status` reach the server at `BOBR_URL` (default `http://localhost:8080`). `bobr serve` runs the server outside Docker; it reads the same `BOBR_*` variables and needs `BOBR_DATABASE_URL`.

## Run from source

From a checkout, `compose.yaml` builds the image instead of pulling it. Write the same `.env` next to it, then:

```sh
docker compose up -d --build
docker compose exec bobr bobr init --project demo
```

To build the binary alone you need `make`, `curl` (or `wget`) and a C compiler for the race detector. You do not need Go: the Makefile installs the pinned Go toolchain into your home folder.

```sh
make build        # builds bin/bobr
bin/bobr version  # prints "bobr dev"
```

See [CONTRIBUTING.md](CONTRIBUTING.md) for tests, the layout and the rules.

## License

Apache-2.0. See [LICENSE](LICENSE).
