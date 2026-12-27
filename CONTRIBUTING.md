# Contributing to bobr

## Build and test

You need `make`, `curl` (or `wget`), a C compiler (the race detector needs cgo) and Docker for the test database. You do not need Go: `scripts/bootstrap-go.sh` downloads the pinned Go release into `${BOBR_GO_HOME:-$HOME/.local/share/bobr/go/<version>}`, checks its SHA-256, and every make target uses that `go`. Nothing is installed system-wide.

| Command | What it does |
| -- | -- |
| `make build` | Builds `bin/bobr` and `bin/fakevendor`. Set `VERSION=...` to stamp a version on `bin/bobr`; the default is `dev`. |
| `make test` | Runs every package's tests with `-race`, at most 4 packages at a time (`-p 4`). `scripts/go-test.sh` splits the slowest, `internal/api` and `internal/store`, across the processes `scripts/go-times.txt` gives them; `SPLIT=` turns that off. `PKG=./internal/cli:TestA,TestB` runs only those tests of a package. |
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
- `cd web && pnpm demo` runs the app on invented fixtures, with no server. In the page's query, before the `#`, `?theme=light` or `?theme=dark` picks the theme, `?fixture=signed-out`, `?fixture=key` and `?fixture=no-me` pick other sign-in states, and `?fixture=empty` shows a project with nothing in it. `#/kit` shows every shared part in each of its states.
- `BOBR_URL=http://127.0.0.1:<port> pnpm dev` runs it against a real bobr.
- `pnpm gen:api` regenerates `web/src/api/schema.ts` after a change to `api/openapi.yaml`. Never edit that file by hand; CI fails when it is stale.
- `pnpm typecheck` and `pnpm vitest run <path>` check what you changed.
- A screen is a folder `web/src/screens/<name>/`; the parts screens share live in `web/src/ui/`, and their styles in `web/src/styles/`. A new page is built from them: `PageHeader`, `Toolbar`, `ListBody`, `DataTable`, `Peek`, `Sheet`, `ObjectEditor`, `StatusMark` and `EntityLink`. [docs/web.md](docs/web.md) says how a screen registers, how a list page and an editor are put together, and how things look.
- A class is one name for the whole app: `web/src/styles/classClash.test.ts` fails when a kit sheet and a screen's sheet take the same one. A screen builds on the kit's parts inside a class of its own.
- The tests under `web/src/test/` hold the whole app to one wording and one look: `everyEditor.test.tsx` and `noJsonForAPerson.test.ts` keep JSON out of what a person edits and reads, and `oneLook.test.ts` keeps a linked name and an amount of money drawn one way. `web/src/ui/Toast.wording.test.ts` reads every toast. A new editor adds its row to `everyEditor.test.tsx`.

### CI

`.github/workflows/ci.yml` runs on every pull request, and once an hour on `main` as a complete run. Its first job, `changes`, lints the whole repo and decides which jobs the change needs: `scripts/ci-changes.sh` for the web, docs, Python and SDK jobs, and `scripts/goplan` for Go. A job the change cannot affect is skipped, which counts as passed.

Go runs in three jobs. `go lint` runs `go mod verify`, `make lint` (`gofmt`, `go vet` and the header and runner checks) and `make build`. `go test (<i>/<n>)` are the test legs, each running `make test` with `LEG=<i>/<n>`. `ci`, the check branch protection requires, passes when `changes`, `go lint` and every leg passed or were skipped.

- **Scope.** A pull request runs the packages whose tests depend, at any depth, on a package it changed. Any file in a package's folder counts as that package: a `.go` file, its `testdata/`, an embedded file. Some tests read a file outside their own package by name: a page in `docs/`, an example, `testdata/`, a file in another package's folder. `scripts/go-readers.txt` lists the packages that read each such file. A file it lists only as read runs only its readers, and skips `go lint`: a change to `docs/` alone runs the few tests that read `docs/`, and its legs skip `make build`, which every other change runs first because some readers, such as the skill trials, run `bin/bobr`. A file the readers file cannot place runs every package: `go.mod`, `go.sum`, the `Makefile`, `scripts/`, `.github/`, and any file outside every package folder that no line holds. `TestReadersListed` in `scripts/goplan` fails when a package reads a path that a change would not lead back to it, and names the line to add. When it names the repo root, it asks you to check by hand what the package reads there. `TestBinReadersListed` does the same for the tests that run a binary `make build` writes in `bin/`: a change to the folder it is built from runs them.
- **Legs.** The selected packages are shared among the legs from the times in `scripts/go-times.txt`, the longest first. A scoped run gets one leg per 240 s of recorded time, 1 to 4; a complete run gets 4. A package missing from the file counts as 30 s. A package with more than one process in the file is split by test name, every nth test per process, and its processes can land in different legs. Every leg computes the same plan from the package list and the leg count, so it needs only its own index.
- **Retry.** In a pull request's leg, a test that fails reruns once, alone. When the rerun passes, the leg passes with a `flaky` warning that names the test: fix that test, do not ignore it. A failure that names no test (a build failure, a panic, a timeout) is not retried, nor is a data race, a real bug however rarely a run hits it, nor are more than 5 failed tests. The hourly run never retries.
- **The hourly complete run.** `main` runs nothing on a push. A scheduler dispatches `ci.yml` on `main` every hour, and the workflow's own schedule is a backup. That run is complete: every job, every Go package in 4 legs, with `-race`, no retry and no pass from the go test cache (`FRESH=1`, which runs each test with `-count=1`): a complete run vouches for its commit, so a cached pass must not stand in for a real one. A commit that already passed a complete run skips every job, unless the run is a dry run. `workflow_dispatch` takes `dry_run`, which the jobs ignore: a CI fixer's rerun sets it, so the rerun of a red commit runs every job even when an earlier run of that commit passed, and the run is then named `ci (dry run)`. A dry run that passes still counts as a complete run for the runs after it. A rerun never counts: a run that passed on a later attempt (Re-run failed jobs) never lets a later run skip the commit.
- **Refreshing the times.** The `go times` job of a complete run prints `scripts/go-times.txt` with the times it measured, in its summary. It warns with `go times drift` when the total, or a package over 60 s, is more than 30% off the file. It never commits. To refresh the file, paste that summary over it in a pull request. The processes column is set by hand.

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
| `scripts/go-test.sh` | Runs `make test`'s `go test` as `scripts/goplan plan` lays it out, with the slowest packages split across processes, one leg's share with `LEG=<i>/<n>`, and a rerun of a failed test with `RETRY=1`. |
| `scripts/goplan/` | Plans CI's Go tests: the packages a change reaches (`scope`), one leg's processes (`plan`), a complete run's times (`times`), and whether a commit already passed a complete run (`passed`). |
| `scripts/go-readers.txt` | The Go tests a change to a file outside the import graph runs, such as `docs/` or `examples/`. |
| `scripts/go-times.txt` | The seconds each Go test package took in a complete CI run, from which the legs are planned. |
| `scripts/third-party-notices.sh`, `THIRD_PARTY_NOTICES` | Write and hold the licenses of the code the binary bundles, shipped in the image and the archives. |
| `Makefile` | Build, test and lint targets. |
| `scripts/ci-changes.sh` | Decides from a change's files which of the web, docs, Python and SDK jobs it needs: a job runs unless every changed file is one it never reads. |
| `.github/workflows/ci.yml` | CI, on pull requests and hourly on `main` (see [CI](#ci)): Go lint and build, the Go test legs, the SDKs and their shared cases, the docs and the web app's build. A Go change runs the web job for its third-party notices only. |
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
