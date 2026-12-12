# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# Every target uses the Go toolchain that scripts/bootstrap-go.sh pins and
# installs into your home folder, so no Go install is needed.

VERSION ?= dev
PKG ?= ./...

# The shared test Postgres is the container BOBR_TEST_PG_NAME. When it exists,
# `make test` uses the host port it publishes, read with `docker port`, unless
# BOBR_TEST_PG_SOCKET=1 (below).
# BOBR_TEST_PG_PORT only picks the port when `make test-db` creates it;
# 0 lets Docker pick a free one.
BOBR_TEST_PG_NAME ?= bobr-test-pg
BOBR_TEST_PG_PORT ?= 54329
test_pg_port = $(or $(shell docker port '$(BOBR_TEST_PG_NAME)' 5432/tcp 2>/dev/null | sed -n '1s/.*://p'),$(BOBR_TEST_PG_PORT))

# BOBR_TEST_PG_SOCKET=1 reaches the test Postgres over a Unix socket instead:
# the container mounts a host directory at /var/run/postgresql, where Postgres
# creates its socket, and make test connects to the socket in the directory the
# container mounts. make test-db gives a new container BOBR_TEST_PG_SOCKET_DIR.
# A published port goes through the Docker daemon's port forwarding, which under
# rootless Docker is a user-space proxy that can drop connections under load. CI
# turns the socket on; the port stays the default, because Docker Desktop cannot
# share a Unix socket with the host.
BOBR_TEST_PG_SOCKET ?=
BOBR_TEST_PG_SOCKET_DIR ?= /tmp/$(BOBR_TEST_PG_NAME)-$(shell id -u)
test_pg_socket = $(filter 1,$(BOBR_TEST_PG_SOCKET))
test_pg_socket_dir = $(or $(shell docker container inspect -f '{{range .Mounts}}{{if eq .Destination "/var/run/postgresql"}}{{.Source}}{{end}}{{end}}' '$(BOBR_TEST_PG_NAME)' 2>/dev/null),$(BOBR_TEST_PG_SOCKET_DIR))
BOBR_TEST_DATABASE_URL ?= $(if $(test_pg_socket),postgres://postgres:bobr@/postgres?host=$(test_pg_socket_dir)&sslmode=disable,postgres://postgres:bobr@127.0.0.1:$(test_pg_port)/postgres?sslmode=disable)

# Resolved once, on first use, so `make clean` never downloads Go.
go_bin = $(or $(shell ./scripts/bootstrap-go.sh),$(error could not install Go, see the message above))
GO = $(eval GO := $$(go_bin))$(GO)

# Never let the go command fetch a different toolchain.
export GOTOOLCHAIN := local

.PHONY: build test lint test-db clean web sdk-cases notices \
	py-test docs docs-lint docs-test skill-trial demo demo-check \
	seed

build:
	$(GO) build -trimpath -ldflags "-X main.version=$(VERSION)" -o bin/bobr ./cmd/bobr
	$(GO) build -trimpath -o bin/fakevendor ./internal/fakevendor/cmd/fakevendor
	$(GO) build -trimpath -o bin/fake-runner ./internal/eval/subscription/cmd/fake-runner

# go test -race on PKG; scripts/go-test.sh splits the slowest packages across processes. CI sets LEG=<i>/<n>
# to run one leg's share, RETRY=1 on pull requests to rerun a failed test once, and FRESH=1 on complete runs
# to take no pass from the go test cache.
test:
	BOBR_TEST_DATABASE_URL='$(BOBR_TEST_DATABASE_URL)' ./scripts/go-test.sh '$(GO)' $(PKG)

# Runs the shared SDK test cases against an SDK's driver: make sdk-cases DRIVER="<command>".
# The command runs with sh -c from the repo root; see sdk/testcases/README.md. CASES, a
# regexp on case names, runs only the cases it matches: make sdk-cases DRIVER="..." CASES='^call$'.
# The 15-minute timeout leaves room over the slowest runs (a Python pass took up to 10 minutes on a
# busy CI runner) and still ends a stuck run with a goroutine dump before an SDK job's 20 minutes.
sdk-cases:
	@if [ -z "$$DRIVER" ]; then echo 'usage: make sdk-cases DRIVER="<command that runs your SDK driver from the repo root>" [CASES="<regexp on case names>"]' >&2; exit 2; fi
	BOBR_SDK_DRIVER="$$DRIVER" BOBR_TEST_DATABASE_URL='$(BOBR_TEST_DATABASE_URL)' $(GO) test -race -count=1 -timeout 15m -run "TestCasesWithSDKDriver$${CASES:+/$$CASES}" ./sdk/testcases/runner/

# The Python SDK, the docs, the skills and the demo. Each target runs one script in scripts/.
# PAGE, COMPOSE, SKILL and AGENT reach the scripts through the environment, as DRIVER does.

# Lints, type-checks and tests the Python SDK in sdk/python: ruff, pyright strict, pytest.
py-test:
	./scripts/py-test.sh

# Writes the generated docs: docs/reference/, docs/llms.txt and docs/llms-full.txt.
docs: build
	./scripts/docs.sh

# Lints every docs page and skill.
docs-lint: docs
	./scripts/docs-lint.sh

# Runs every test: demo page, or PAGE=docs/<page>.md, on a fresh demo stack; COMPOSE=1 on the compose stack.
docs-test: build
	BOBR_TEST_DATABASE_URL='$(BOBR_TEST_DATABASE_URL)' ./scripts/docs-test.sh

# Runs a coding agent, AGENT, on the skill trial SKILL (skills/trials/<SKILL>.md) against the demo.
skill-trial: build
	./scripts/skill-trial.sh

# Brings the demo compose stack up.
demo:
	./scripts/demo.sh up

# Checks the accuracies of the demo's fake vendor rules.
demo-check: build
	./scripts/demo-check.sh

lint:
	@out=$$(find . -path ./web/node_modules -prune -o -name '*.go' -print | xargs $(dir $(GO))gofmt -l); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi
	$(GO) vet ./...
	./scripts/check-license-headers.sh
	./scripts/check-workflow-runners.sh
	./scripts/check-openapi-enums.sh

# Refreshes the catalog seed the binary embeds: models.dev's api.json and LiteLLM's
# model_prices_and_context_window.json (both MIT, see NOTICE), gzipped into SEED_DIR,
# and the day it fetched them into SEED_DIR/date.txt: the as_of of the seed's prices.
# A failed fetch stops before the committed files change. Then TestSeedParses checks
# the new files parse. It runs at build time only; bobr never fetches the seed.
SEED_DIR := internal/modelcat/seed
SEED_CURL := curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' --max-time 60 --max-filesize 33554432

seed:
	$(SEED_CURL) -o $(SEED_DIR)/modelsdev.json.tmp https://models.dev/api.json
	$(SEED_CURL) -o $(SEED_DIR)/litellm.json.tmp https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json
	gzip -9 -n -c $(SEED_DIR)/modelsdev.json.tmp > $(SEED_DIR)/modelsdev.json.gz
	gzip -9 -n -c $(SEED_DIR)/litellm.json.tmp > $(SEED_DIR)/litellm.json.gz
	date -u +%Y-%m-%d > $(SEED_DIR)/date.txt
	rm -f $(SEED_DIR)/modelsdev.json.tmp $(SEED_DIR)/litellm.json.tmp
	$(GO) test -count=1 -run '^TestSeedParses$$' ./internal/modelcat/

# Writes THIRD_PARTY_NOTICES, the licenses of the Go modules and web packages the
# binary bundles. Run it after a change to go.mod or web/package.json. Needs pnpm.
notices:
	./scripts/third-party-notices.sh

# Builds the web app into web/static/app, which the next make build embeds. Needs Node 24 and pnpm.
web:
	cd web && pnpm install --frozen-lockfile && pnpm build

test-db:
	@BOBR_TEST_PG_NAME='$(BOBR_TEST_PG_NAME)' BOBR_TEST_PG_PORT='$(BOBR_TEST_PG_PORT)' BOBR_TEST_PG_SOCKET_DIR='$(if $(test_pg_socket),$(BOBR_TEST_PG_SOCKET_DIR))' ./scripts/test-db.sh

clean:
	rm -rf bin
