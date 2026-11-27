# Contributing to bobr

## Build and test

You need `make`, `curl` (or `wget`), a C compiler (the race detector needs cgo) and Docker for the test database. You do not need Go: `scripts/bootstrap-go.sh` downloads the pinned Go release into `${BOBR_GO_HOME:-$HOME/.local/share/bobr/go/<version>}`, checks its SHA-256, and every make target uses that `go`. Nothing is installed system-wide.

| Command | What it does |
| -- | -- |
| `make build` | Builds `bin/bobr` and `bin/fakevendor`. Set `VERSION=...` to stamp a version on `bin/bobr`; the default is `dev`. |
| `make test` | Runs every package's tests with `-race`, at most 4 packages at a time (`-p 4`). `scripts/go-test.sh` splits the slowest, `internal/api` and `internal/store`, across several processes; `SPLIT=` turns that off. |
| `make test PKG=./internal/core/...` | Runs the tests of one package. |
| `make lint` | Fails when `gofmt -l` prints a file, when `go vet ./...` fails, when a file lacks the license header, or when a workflow job's `runs-on` lacks the fork guard. |
| `make test-db` | Starts the shared test Postgres and waits until it is ready. |
| `make web` | Builds the web app into `web/static/app`, so the next `make build` embeds it. Needs Node 24. |
| `make notices` | Writes `THIRD_PARTY_NOTICES`, the licenses of the Go modules and web packages the binary bundles. Needs Node 24 and pnpm. |
| `make clean` | Removes `bin/`. |

After a change to `go.mod` or `web/package.json`, run `make notices` and commit `THIRD_PARTY_NOTICES`: CI fails when it is stale.

No test calls a paid vendor: tests use the fake vendor in `internal/fakevendor`, in-process from Go or as `bin/fakevendor` from a script or another container, scripted over HTTP with its control routes under `/_fake/`. [docs/fake-vendor.md](docs/fake-vendor.md) describes its vendor paths, flags and control routes, and how to add a vendor's emulation to it.

### The test database

Tests that need Postgres use one shared container, `bobr-test-pg` (Postgres 17). `make test-db` (`scripts/test-db.sh`) starts it, creates it on first use, and waits until `pg_isready` succeeds:

```sh
docker start bobr-test-pg  # or, when it does not exist:
docker run -d --name bobr-test-pg -e POSTGRES_PASSWORD=bobr -p 127.0.0.1:54329:5432 postgres:17 -c max_connections=500
```

When the container exists but does not start, for example because something else took its port, runs without publishing 5432 on the host, or allows fewer than 500 connections (`make test` runs up to ten test processes at once), `make test-db` removes it and creates it again.

It exports nothing. Tests read `BOBR_TEST_DATABASE_URL`, defaulting to:

```
postgres://postgres:bobr@127.0.0.1:54329/postgres?sslmode=disable
```

`make test` sets `BOBR_TEST_DATABASE_URL` for you, unless you set it yourself: when `bobr-test-pg` exists, it reads the host port the container publishes with `docker port bobr-test-pg 5432/tcp` and uses that, so a container created on another port just works. `BOBR_TEST_PG_PORT` (default 54329) only picks the port when `make test-db` creates the container, for example `make test-db BOBR_TEST_PG_PORT=54339` when 54329 is taken. `BOBR_TEST_PG_PORT=0` lets Docker pick a free port, which `make test` then reads back. CI uses 0 unless the repo variable `BOBR_TEST_PG_PORT` sets a port. `BOBR_TEST_PG_NAME` (default `bobr-test-pg`) names the container, for both `make test-db` and `make test`.

`BOBR_TEST_PG_SOCKET=1` reaches the database over a Unix socket instead of the port, on Linux. The container then mounts a host directory at `/var/run/postgresql`, where Postgres creates its socket: `make test-db` gives a new container `BOBR_TEST_PG_SOCKET_DIR` (default `/tmp/<container name>-<your uid>`), and recreates one that keeps its socket only inside the container. `make test` reads the directory the container mounts with `docker container inspect` and sets `BOBR_TEST_DATABASE_URL` to `postgres://postgres:bobr@/postgres?host=<that directory>&sslmode=disable`. The container still publishes its port. CI turns this on: a published port goes through the Docker daemon's port forwarding, and with several self-hosted runners on one host, each with its own rootless Docker daemon, that forwarding drops connections when several test jobs run at once. It stays off by default because Docker Desktop cannot share a Unix socket with the host. Under rootful Docker the container's postgres user takes the directory over, so you may need `sudo` to remove it.

Each test run creates its own throwaway database on that server and drops it at the end, so parallel runs do not collide. A test process migrates one template database (`bobr_tmpl_*`) the first time a test asks for a database, and copies it for each test after that; the next test process drops a template whose process is gone. Do not remove the container on a machine others share.

For local development outside tests, `deploy/compose.yaml` runs a Postgres 17 for `bobr serve`.

### Web app

The web app in `web/` is React and TypeScript, built by Vite. It needs Node 24 (`web/.node-version`) and pnpm, whose version `packageManager` in `web/package.json` pins: Corepack, or a pnpm that reads that field, switches to it by itself.

- `make web`, then `make build`, embeds the app in `bin/bobr`, which serves it at `/`. Without `make web`, the binary serves a page that says how to build it.
- `cd web && pnpm demo` runs the app on invented fixtures, with no server. `?fixture=signed-out`, `?fixture=key` and `?fixture=no-me` pick other sign-in states.
- `BOBR_URL=http://127.0.0.1:<port> pnpm dev` runs it against a real bobr.
- `pnpm gen:api` regenerates `web/src/api/schema.ts` after a change to `api/openapi.yaml`. Never edit that file by hand; CI fails when it is stale.
- `pnpm typecheck` and `pnpm vitest run <path>` check what you changed.

### Moving to a new Go release

Copy the version and the four archive hashes from `https://go.dev/dl/?mode=json` into `scripts/bootstrap-go.sh`, and set the same version in the `go` line of `go.mod`.

## Layout

The folder names are a contract: later work adds files inside them.

| Path | What it holds |
| -- | -- |
| `cmd/bobr/main.go` | The entry point: prints usage and `bobr version`. |
| `internal/core/` | Types and interfaces only, no logic beyond validation helpers. |
| `internal/config/` | Server config from the environment. |
| `internal/store/migrations/` | SQL migrations, embedded in the binary. |
| `internal/server/` | The HTTP server and `wire.go`. |
| `internal/api/` | HTTP handlers. |
| `internal/registry/` | Snapshots and resolution. |
| `internal/adapter/openai/` | The OpenAI-compatible vendor adapter. |
| `internal/adapter/anthropic/` | The Anthropic vendor adapter. |
| `internal/simple/` | Small stand-ins for the call-path parts. Tests use them as doubles; `wire.go` wires only the hooks. |
| `internal/catalog/` | The command catalog the CLI and the MCP server share. |
| `internal/cli/` | The command line tool. |
| `internal/fakevendor/` | The fake vendor tests use. |
| `internal/testdb/` | The test helper that makes a throwaway database. |
| `api/openapi.yaml` | The API contract. |
| `sdk/testcases/` | Shared SDK test cases. |
| `web/` | The web app, built into the binary. |
| `deploy/compose.yaml` | Postgres 17 for local development. |
| `Dockerfile` | The bobr image. |
| `compose.yaml` | bobr and Postgres 17, for running bobr from a checkout or a release, and the fake vendor under the profile `fake`. |
| `scripts/release-binaries.sh`, `scripts/release-compose.sh` | Build the release archives and the release's `compose.yaml`. |
| `scripts/bootstrap-go.sh` | Installs the pinned Go toolchain. |
| `scripts/check-license-headers.sh` | Lists source files without the license header. |
| `scripts/check-workflow-runners.sh` | Lists workflow jobs a pull request from a fork could run on a self-hosted runner. |
| `scripts/test-db.sh` | Starts the shared test Postgres for `make test-db`. |
| `scripts/go-test.sh` | Runs `make test`'s `go test`, with the slowest packages split across processes. |
| `scripts/third-party-notices.sh`, `THIRD_PARTY_NOTICES` | Write and hold the licenses of the code the binary bundles, shipped in the image and the archives. |
| `Makefile` | Build, test and lint targets. |
| `scripts/ci-changes.sh` | Decides from a change's files which CI jobs it needs: a job runs unless every changed file is one it never reads. |
| `.github/workflows/ci.yml` | CI: lint, build, test database, tests, the SDKs and their shared cases, the docs and the web app's build. Its first job, changes, lints the whole repo and runs `scripts/ci-changes.sh`; a job the change cannot affect is skipped, which counts as passed. A Go change runs the web job for its third-party notices only. |
| `.github/workflows/release.yml` | Releases: images, archives, checksums and the GitHub release. |

## Releasing

Push a tag `vX.Y.Z` from `main` (`vX.Y.Z-rc.1` for a pre-release):

```sh
git tag v0.1.0 origin/main && git push origin v0.1.0
```

The `release` workflow builds the images for `linux/amd64` and `linux/arm64` and pushes them to `ghcr.io/ken-technology/bobr` as `X.Y.Z` and `X.Y`, builds the Linux and macOS archives with `checksums.txt`, and publishes a GitHub release with them and a `compose.yaml` that names the image by digest. While the repository is public it also adds provenance and an SBOM to the image, signs it with cosign and attests the image and the archives.

A pull request that touches `Dockerfile`, `.dockerignore`, `compose.yaml`, `scripts/release-*.sh` or the workflow runs it as a dry run: everything is built, nothing is pushed, signed, attested or released. You can also start a dry run by hand from the Actions tab.

## Rules

1. **No private data in the repo.** No operation names from a real product, no negotiated prices, no keys, no customer text. Examples use invented names.
2. **The OpenAPI file is the contract.** A change to the API starts in `api/openapi.yaml`. Generated code is never edited by hand.
3. **The call path adds no vendor SDKs.** Adapters speak HTTP directly, so the dependency list stays short. Every new dependency is named in the pull request with the reason.
4. **Every change to config is audited and revertible.** No write path skips the audit row.
5. **A call row is written for every attempt,** including refused and failed ones, and writing it never delays or fails the call.
6. **Sensitive means never stored.** No capture, no response cache, no text in logs or spans, whatever else is configured.
7. **Database changes are forward-only migrations** shipped inside the binary and applied at start. A migration never rewrites a released one.

   `internal/store/migrations/0001_init.sql` may still be edited until the first release tag or the first production deploy, whichever comes first. From then on it is frozen, and every schema change is a new numbered migration.
8. **Tests come with the change.** Each behavior a caller can see has a test. Vendor behavior is tested against a local fake vendor, never a paid call.
9. **Every source and config file carries the Apache-2.0 header.** `.go`, `.sh`, `.sql`, `.ts`, `.tsx`, `.js`, `.mjs`, `.cs`, `.yaml` and `.yml` files, `Dockerfile` and `Makefile` start with:

   ```
   // Copyright 2026 The bobr Authors
   // SPDX-License-Identifier: Apache-2.0
   ```

   with the comment marker of the language (`//`, `#` or `--`), after the `#!` line in scripts. `.css` files wrap each line in `/* */`; `.csproj` and `.html` files in `<!-- -->`, in HTML right after the `<!doctype html>` line. JSON, SVG and Markdown files and `web/pnpm-lock.yaml` are exempt. `make lint` checks it.
10. **Releases** are built in CI from a tag, with checksums and actions pinned by commit. Provenance and signed images are added when the repo is public.
11. **Writing:** docs and messages use plain words and simple dashes.

## Dependencies

Non-test code may use only `github.com/jackc/pgx/v5`, `gopkg.in/yaml.v3`, `golang.org/x/sync` (the call body budget) and `github.com/golang-jwt/jwt/v5` (sign-in: the ID token's signature and time claims). Tests may also use `github.com/getkin/kin-openapi`, to load and validate `api/openapi.yaml`. HTTP is the standard library: no web framework, no CLI framework, no vendor SDK.

The web app's packages are pinned to exact versions in `web/package.json`, with the lockfile `web/pnpm-lock.yaml`. It uses no component library, CSS framework, router or state library. Each new package is named in the pull request with its license.
