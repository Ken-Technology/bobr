# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# Every target uses the Go toolchain that scripts/bootstrap-go.sh pins and
# installs into your home folder, so no Go install is needed.

VERSION ?= dev
PKG ?= ./...

# The shared test Postgres is the container bobr-test-pg. When it exists,
# `make test` uses the host port it publishes, read with `docker port`.
# BOBR_TEST_PG_PORT only picks the port when `make test-db` creates it.
BOBR_TEST_PG_PORT ?= 54329
test_pg_port = $(or $(shell docker port bobr-test-pg 5432/tcp 2>/dev/null | sed -n '1s/.*://p'),$(BOBR_TEST_PG_PORT))
BOBR_TEST_DATABASE_URL ?= postgres://postgres:bobr@127.0.0.1:$(test_pg_port)/postgres?sslmode=disable

# Resolved once, on first use, so `make clean` never downloads Go.
go_bin = $(or $(shell ./scripts/bootstrap-go.sh),$(error could not install Go, see the message above))
GO = $(eval GO := $$(go_bin))$(GO)

# Never let the go command fetch a different toolchain.
export GOTOOLCHAIN := local

.PHONY: build test lint test-db clean web sdk-cases notices

build:
	$(GO) build -trimpath -ldflags "-X main.version=$(VERSION)" -o bin/bobr ./cmd/bobr
	$(GO) build -trimpath -o bin/fakevendor ./internal/fakevendor/cmd/fakevendor

test:
	BOBR_TEST_DATABASE_URL='$(BOBR_TEST_DATABASE_URL)' $(GO) test -race -p 4 -timeout 20m $(PKG)

# Runs the shared SDK test cases against an SDK's driver: make sdk-cases DRIVER="<command>".
# The command runs with sh -c from the repo root; see sdk/testcases/README.md.
sdk-cases:
	@if [ -z "$$DRIVER" ]; then echo 'usage: make sdk-cases DRIVER="<command that runs your SDK driver from the repo root>"' >&2; exit 2; fi
	BOBR_SDK_DRIVER="$$DRIVER" BOBR_TEST_DATABASE_URL='$(BOBR_TEST_DATABASE_URL)' $(GO) test -race -count=1 -run TestCasesWithSDKDriver ./sdk/testcases/runner/

lint:
	@out=$$(find . -path ./web/node_modules -prune -o -name '*.go' -print | xargs $(dir $(GO))gofmt -l); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi
	$(GO) vet ./...
	./scripts/check-license-headers.sh
	./scripts/check-workflow-runners.sh
	./scripts/check-openapi-enums.sh

# Writes THIRD_PARTY_NOTICES, the licenses of the Go modules and web packages the
# binary bundles. Run it after a change to go.mod or web/package.json. Needs pnpm.
notices:
	./scripts/third-party-notices.sh

# Builds the web app into web/static/app, which the next make build embeds. Needs Node 24 and pnpm.
web:
	cd web && pnpm install --frozen-lockfile && pnpm build

test-db:
	@if docker container inspect bobr-test-pg >/dev/null 2>&1; then \
		docker start bobr-test-pg >/dev/null; \
	else \
		docker run -d --name bobr-test-pg -e POSTGRES_PASSWORD=bobr \
			-p 127.0.0.1:$(BOBR_TEST_PG_PORT):5432 postgres:17 >/dev/null; \
	fi
	@i=0; until docker exec bobr-test-pg pg_isready -q -h 127.0.0.1 -U postgres; do \
		i=$$((i + 1)); \
		if [ $$i -ge 60 ]; then echo "bobr-test-pg is not ready after 60s" >&2; exit 1; fi; \
		sleep 1; \
	done
	@echo "test Postgres ready on $$(docker port bobr-test-pg 5432/tcp | head -n 1)"

clean:
	rm -rf bin
