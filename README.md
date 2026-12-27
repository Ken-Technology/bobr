# bobr

bobr is an open-source, self-hosted control plane for AI calls, written in Go. Every AI call from your apps goes through one gateway. A registry says which model each named operation runs, with variants for A/B tests, and each model carries a route: ordered tiers of vendors with weights, limits and fallback rules. A ledger records one row per vendor attempt, so you can see what every call cost and why it went where it did. Changes to the registry are audited and can be reverted.

**Status:** Early releases. [The latest release](https://github.com/Ken-Technology/bobr/releases/latest) has the image, the archives and `compose.yaml`; [Install from a release](#install-from-a-release) runs it.

## Docs

The docs live in `docs/`. Start with [the quickstart](docs/quickstart.md); [what bobr is](docs/index.md) gives the overview.

- [Observability](docs/observability.md): spans to your trace backend, spans in from apps that skip the gateway, analytics, alerts, channels and `/metrics`.
- [Traces](docs/traces.md): agent traces kept whole, with sessions, users, scores, comments, export and deletion.
- [The app](docs/surfaces/app.md): the web app built into the binary: its sections, Home, how every list and editor works, and what each screen shows.

## Local start

With the `bobr` binary (`make build`, or [a release archive](#the-binary)) and Docker, one command runs bobr on your machine:

```sh
bobr up --fake
```

```text
bobr is running at http://localhost:8080
Store: Postgres in Docker container bobr-up-1a2b3c4d5e6f, data in volume bobr-up-1a2b3c4d5e6f-data
Admin key (saved to ~/.config/bobr/config.json, shown once): bobr_...
```

bobr runs in your own process, on `127.0.0.1` and `::1`. Postgres 17 runs in a Docker container that `bobr up` starts, reuses and stops, with the image `compose.yaml` pins; the first start pulls it, up to three times when the registry fails a pull, and once when the failure cannot pass, such as a rate limit or a login the registry refuses. What it makes:

- **The folder** `~/.bobr` (mode 0700) holds `master.key`, which seals the vendor keys bobr stores, `postgres.password`, the lock file `up.lock` and the ledger's spill file. Keep the two keys: without them the data in the volume cannot be read.
- **In Docker:** the container `bobr-up-<h>` and its volume `bobr-up-<h>-data`, where `<h>` is the first 12 hex digits of the SHA-256 of the folder's absolute path, so each folder has its own. Postgres listens on `127.0.0.1` at a port Docker picks.
- **On a new database:** the project `default` and its admin key, printed once and saved in `~/.config/bobr/config.json`, as `bobr init` does, unless that file exists. Then the app opens in your browser: sign in with the admin key. It opens on Home, where Get started lists what a new project still has to set up.
- **With `--fake`:** the fake vendor runs as a child process, and `bobr up` registers vendor `fake`, model `fake-small`, group `demo` and operation `demo.hello` on it, so a first call works with no vendor key. It needs the `fakevendor` binary next to `bobr` (`make build` and every release archive put it there) or on the `PATH`.

A first call, and its row:

```sh
curl -s http://localhost:8080/v1/calls -H "Authorization: Bearer <admin key>" -H 'Content-Type: application/json' \
  -d '{"operation":"demo.hello","request":{"messages":[{"role":"user","content":[{"type":"text","text":"Hello"}]}]}}'
bobr calls list
```

| Flag | What it does |
| -- | -- |
| `--dir DIR` | the folder (default `~/.bobr`); each folder is its own local start |
| `--port 8080` | the port bobr serves on, on `127.0.0.1` and `::1` |
| `--project default` | the project a new database gets |
| `--no-open` | do not open the browser |
| `--json` | print `{"url", "container", "volume", "admin_key", "config_path"}` in place of the three lines |

Ctrl-C stops bobr, the fake vendor and the container. The volume keeps the data, so the next `bobr up` starts where you left off and prints no key. A second `bobr up` on the same folder exits 1 with "already running". A port another process holds on `127.0.0.1` or `::1` fails at once, with exit 1 and its address, before Docker pulls or starts anything: `localhost` resolves to either. `bobr up` holds the port on both from then on, so no other process can take it while Postgres starts. A machine with no IPv6 loopback gets `127.0.0.1` alone. To remove a local start, run `docker rm -f <container> && docker volume rm <volume>` with the names it printed, then delete the folder. [Observability](docs/observability.md#moving-to-a-server) shows how to move a local start's registry and calls to a server.

## Run from source

You need `git`, Docker with Compose v2 and `openssl`. From a checkout, `compose.yaml` builds the bobr image, the web app included, and runs it next to Postgres 17:

```sh
git clone https://github.com/Ken-Technology/bobr.git
cd bobr
umask 077
[ -e .env ] || { echo "BOBR_MASTER_KEY=$(openssl rand -base64 32)"; echo "POSTGRES_PASSWORD=$(openssl rand -hex 16)"; } > .env
docker compose up -d --build
docker compose exec bobr bobr init --project demo   # prints the admin key once: keep it
docker compose exec bobr bobr status --json         # "ready": true
```

The line writes `.env` only once: a new master key would make every stored vendor key unreadable. Then open the app at `http://127.0.0.1:8080/` and sign in with the admin key.

A second checkout on the same machine needs its own project name, so it gets its own image and volumes: `docker compose -p <name> ...`, or `COMPOSE_PROJECT_NAME=<name>` in its `.env`. Give it its own `BOBR_PORT` too.

To build the binary alone, run `make web` (it needs Node 24 and pnpm), then `make build`. Without `make web`, the binary serves a page that says the app is not built. You need `make` and `curl` (or `wget`), but not Go: the Makefile installs the pinned Go toolchain into your home folder. Only `make test` needs a C compiler, for the race detector.

```sh
make web          # builds the web app into web/static/app
make build        # builds bin/bobr, which embeds it, and bin/fakevendor
bin/bobr version  # prints "bobr dev"
```

See [CONTRIBUTING.md](CONTRIBUTING.md) for tests, the layout and the rules.

## First call

With bobr running, these steps add a vendor, a model, a group of operations, an operation and a key for apps, then make a call. Run them from the folder that holds `compose.yaml`. Each `bobr` command runs inside the container, which holds the admin key `bobr init` saved. `-T` lets a key come in on standard input. Define the alias once:

```sh
alias bobr='docker compose exec -T bobr bobr'
```

The steps call the fake vendor, which answers like OpenAI and needs no vendor account. Start it next to bobr, on the compose network:

```sh
docker compose --profile fake up -d
```

1. Add a vendor: its adapter (`openai` or `anthropic`) and its API base URL. Under compose the fake vendor's URL is `http://fakevendor:9901/v1`; with `bin/bobr serve` on your machine it is `http://127.0.0.1:9901/v1` (see Vendor URLs below). A real vendor takes its own URL, such as `https://api.openai.com/v1`.

   ```sh
   bobr vendor add fake --adapter openai --base-url http://fakevendor:9901/v1
   ```

2. Store the vendor's key; the fake vendor's is `sk-fake-a`. `--value -` reads it from standard input:

   ```sh
   printf sk-fake-a | bobr vendor key set fake --value -
   ```

   Pipe a real key in from a variable or a file, so it stays out of your shell history and the process list: `printf '%s' "$VENDOR_KEY" | bobr vendor key set <vendor> --value -`, or `bobr vendor key set <vendor> --value - < vendor-key.txt`.

3. Add a model with one route tier, the vendor and the vendor's name for the model (the fake vendor takes any name), and its prices in USD per million input and output tokens:

   ```sh
   bobr model add chat-small --tier 'fake=m-1' --price-input 0.5 --price-output 1.5
   ```

4. Add a group that runs the model:

   ```sh
   bobr group add support --model chat-small
   ```

5. Add an operation, one named kind of call your app makes, to the group:

   ```sh
   bobr op add support.reply --group support
   ```

6. Create a key for your app with the role `call`. It prints the key once: keep it.

   ```sh
   bobr key create app --role call
   ```

7. Make a call with that key, naming the operation in `X-Bobr-Operation`:

   ```sh
   BOBR_CALL_KEY=<the call key>
   curl http://127.0.0.1:8080/v1/chat/completions \
     -H "Authorization: Bearer $BOBR_CALL_KEY" \
     -H 'X-Bobr-Operation: support.reply' \
     -H 'Content-Type: application/json' \
     -d '{"model": "chat-small", "messages": [{"role": "user", "content": "Say hello."}]}'
   ```

   The answer is the vendor's chat completion in OpenAI's format, with `X-Bobr-Model`, `X-Bobr-Vendor` and `X-Bobr-Cost` headers.

   The call is now the first row of Calls in the app. The app also walks through this step: Send a call, in the header of Calls, makes a key, fills a snippet with your server's address and waits for the call to arrive ([The app](docs/surfaces/app.md#send-your-first-call)).

The operation picks the model, not the request: `support.reply` runs the model its group sets, `chat-small`, whatever `model` the request names, and bobr sends the vendor its own model name from the route. bobr reads the request's `model` only for an operation that sets no model: a new one, which bobr registers in the group `unsorted` on its first call, or one still in that group. Such a call runs the bobr model the request names, such as `chat-small`.

To point an OpenAI client at bobr, give it the base URL `http://127.0.0.1:8080/v1` and the call key as its API key.
Set `X-Bobr-Operation` as a default header, or send it with each request when the operations differ.

**Vendor URLs.** A vendor's base URL must be reachable from inside the bobr container, where `127.0.0.1` is the container itself, not your machine: that is why the fake vendor ([docs/fake-vendor.md](docs/fake-vendor.md)) runs on the compose network, at `http://fakevendor:9901/v1`. `docker compose stop fakevendor` stops it. With bobr outside Docker (`bin/bobr serve` and `bin/bobr init`, as under [The binary](#the-binary)), run `bin/fakevendor -key sk-fake-a` next to it, from `make build` or a release archive. Then run the steps above with `bin/bobr` in place of the alias, `--base-url http://127.0.0.1:9901/v1`, and bobr's own port in the `curl` line.

**Azure OpenAI.** Use its v1 endpoint, because bobr refuses a base URL with a query string, so the `?api-version=` endpoints cannot be used. The vendor model in `--tier` is your deployment name.

```sh
bobr vendor add azure --adapter openai --base-url https://<resource>.openai.azure.com/openai/v1 --key-header api-key
```

## Install from a release

You can skip the checkout. You need Docker with Compose v2 and `openssl`. Each release has a `compose.yaml` that runs bobr and Postgres 17, with the bobr image pinned by digest:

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

Then open the app at `http://127.0.0.1:8080/`. compose publishes bobr's port on `127.0.0.1` only, so it is reachable from this machine until you put a proxy with TLS in front of it. A `bobr` CLI on this machine reaches it at its default URL, `http://127.0.0.1:8080`, with the admin key in `BOBR_KEY`. Set `BOBR_PORT` in `.env` to use another host port, and `BOBR_URL=http://127.0.0.1:<port>` for the CLI.

## What `.env` holds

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
| `BOBR_MEDIA_MAX_BYTES` | The largest body a media route (audio, OCR, images) reads, such as `100MiB` (the default, or `BOBR_BODY_BUDGET` when that is smaller). At most `BOBR_BODY_BUDGET`. |
| `BOBR_SPEECH_MAX_BYTES` | The largest speech answer bobr holds, such as `25MiB` (the default). From `1MiB` to `1GiB`. |
| `BOBR_REALTIME_MAX_SOCKETS` | The realtime sockets (`GET /v1/realtime/{kind}`) one process holds at once, such as `256` (the default). From `1` to `100000`. A socket over it is refused with 503 `limited`. |
| `BOBR_MEDIA_FETCH` | `on` (default) or `off`: whether bobr fetches a media URL for a vendor that cannot fetch it itself. With `off`, such a URL is refused. bobr never fetches one from loopback or a private address. |
| `BOBR_LOG_LEVEL` | `debug`, `info` (default), `warn` or `error`. |
| `BOBR_BATCH_TICK` | How often the batch scheduler runs a round, such as `10s` (the default); at least `1s`. |
| `BOBR_BATCH_WORKERS` | The sync and flex batch rows one process runs at once, `32` by default; at least 1. |
| `BOBR_CATALOG_DIR` | The folder, an absolute path inside the bobr container, that a `file` catalog source reads ([docs/catalog-file.md](docs/catalog-file.md)). Unset means no file source runs. |
| `BOBR_CATALOG_OFFLINE` | `true` fetches no public model catalog; the catalog built into bobr still loads. Default `false`. |
| `BOBR_CATALOG_ADMIN_PROJECT` | The project whose `catalog_source` objects set the catalog sources every project shares. Unset means the oldest project. |

After you change `.env`, run `docker compose up -d` again.

## Sign-in with OpenID Connect

Without it, the app signs in with a bobr API key of the role `read` or higher, such as the admin key. To let people sign in with your identity provider, register bobr there with the redirect URL `<BOBR_PUBLIC_URL>/auth/callback` (for example `https://bobr.example.com/auth/callback`), then add to `.env`:

```sh
BOBR_PUBLIC_URL=https://bobr.example.com
BOBR_OIDC_ISSUER=https://accounts.example.com
BOBR_OIDC_CLIENT_ID=<client id>
BOBR_OIDC_CLIENT_SECRET=<client secret>
BOBR_OIDC_ALLOWED_DOMAINS=example.com   # optional: the email domains that may sign in
```

`BOBR_PUBLIC_URL` must be an https URL with no path (http only on localhost) when sign-in is on: the sign-in cookies need it. Signing in with Auth0, whose issuer ends with `/`, is in [docs/run/security.md](docs/run/security.md#sign-in-with-auth0).

### Who may sign in

Nobody can sign in until the project's members name them. Before the first sign-in, make yourself an admin:

```sh
docker compose exec bobr bobr member set you@example.com --role admin --note "first admin"
```

`@example.com` in place of an email lets everyone at that domain sign in. The roles are `read`, `change` and `admin`. `docker compose exec bobr bobr member list` shows the members.

## Running it

- **Health.** The image has no shell and no HTTP client, so a health probe asks `GET /healthz` from outside the container, such as `curl -f http://127.0.0.1:8080/healthz`. It needs no key. Do not probe with `bobr status`: it needs a key and reads the database.
- **Stopping.** `docker compose stop` (or a restart or an upgrade) waits for the calls in flight before bobr closes the ledger, up to `BOBR_SHUTDOWN_TIMEOUT`: a Go duration such as `120s` (the default) or `5m` for long streams. bobr then takes up to 40 seconds more for the background jobs, the capture writer, the ledger and the closers. Docker kills bobr at `stop_grace_period` in `compose.yaml`, `170s`; when you raise `BOBR_SHUTDOWN_TIMEOUT`, keep `stop_grace_period` at least 40 seconds above it.
- **Memory.** Give each bobr process `BOBR_BODY_BUDGET` (default 512 MiB) plus about 1 GiB.
- **Data.** Postgres keeps its data in the volume `bobr_postgres-data`. bobr runs on a read-only file system as a non-root user; its home, the volume `bobr_bobr-home`, holds the config file `bobr init` writes and the ledger's spill file, so no call row is lost on a restart. Under another project name the volumes start with that name instead of `bobr`.
- **Upgrading.** Download the new release's `compose.yaml` over the old one and run `docker compose up -d`. Migrations run when bobr starts.

## Verifying a release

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

## The binary

Each release also has `bobr_<version>_<os>_<arch>.tar.gz` for Linux and macOS, on amd64 and arm64; `make build` makes the same binary from source. Use it as the CLI from your own machine: `bobr init` and `bobr status` reach the server at `BOBR_URL` (default `http://127.0.0.1:8080`).

`bobr serve` runs the server outside Docker. It reads the same `BOBR_*` variables and needs `BOBR_MASTER_KEY` and `BOBR_DATABASE_URL`. It listens on `:8080`, on every interface, unless `BOBR_LISTEN` says otherwise, such as `127.0.0.1:8080`. For a try on your own machine, `deploy/compose.yaml` runs a Postgres 17 for it:

```sh
docker compose -f deploy/compose.yaml up -d
export BOBR_DATABASE_URL='postgres://bobr:bobr@127.0.0.1:5432/bobr?sslmode=disable'
export BOBR_MASTER_KEY=<a key from: openssl rand -base64 32>   # keep it: a new one makes every stored vendor key unreadable
BOBR_LISTEN=127.0.0.1:8080 bin/bobr serve
```

Then, in another shell, `bin/bobr init --project demo` saves the admin key in your home folder for the next `bin/bobr` commands.

Each archive holds `LICENSE`, `NOTICE` and `THIRD_PARTY_NOTICES`, the licenses of the code the binary bundles; the image holds all three in `/usr/share/doc/bobr/`.

Each archive also holds `fakevendor`, the fake vendor of [First call](#first-call), and the image holds it in `/usr/local/bin/fakevendor`, which the compose profile `fake` runs.

## License

Apache-2.0. See [LICENSE](LICENSE). [THIRD_PARTY_NOTICES](THIRD_PARTY_NOTICES) lists the licenses of the code bobr bundles.
