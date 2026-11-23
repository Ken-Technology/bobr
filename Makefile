# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# Every target uses the Go toolchain that scripts/bootstrap-go.sh pins and
# installs into your home folder, so no Go install is needed.

VERSION ?= dev
PKG ?= ./...

# The shared test Postgres. Change the port only when 54329 is taken on your
# machine; tests then need BOBR_TEST_DATABASE_URL, which `make test` sets.
BOBR_TEST_PG_PORT ?= 54329
BOBR_TEST_DATABASE_URL ?= postgres://postgres:bobr@127.0.0.1:$(BOBR_TEST_PG_PORT)/postgres?sslmode=disable

# Resolved once, on first use, so `make clean` never downloads Go.
go_bin = $(or $(shell ./scripts/bootstrap-go.sh),$(error could not install Go, see the message above))
GO = $(eval GO := $$(go_bin))$(GO)

# Never let the go command fetch a different toolchain.
export GOTOOLCHAIN := local

.PHONY: build test lint test-db clean

build:
	$(GO) build -trimpath -ldflags "-X main.version=$(VERSION)" -o bin/bobr ./cmd/bobr

test:
	BOBR_TEST_DATABASE_URL='$(BOBR_TEST_DATABASE_URL)' $(GO) test -race -p 4 $(PKG)

lint:
	@out=$$($(dir $(GO))gofmt -l .); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi
	$(GO) vet ./...
	./scripts/check-license-headers.sh

test-db:
	@if docker container inspect bobr-test-pg >/dev/null 2>&1; then \
		docker start bobr-test-pg >/dev/null; \
	else \
		docker run -d --name bobr-test-pg -e POSTGRES_PASSWORD=bobr \
			-p 127.0.0.1:$(BOBR_TEST_PG_PORT):5432 postgres:17 >/dev/null; \
	fi
	@published=$$(docker port bobr-test-pg 5432/tcp | head -n 1); \
	case "$$published" in \
	*:$(BOBR_TEST_PG_PORT)) ;; \
	*) echo "bobr-test-pg publishes $$published, not port $(BOBR_TEST_PG_PORT): set BOBR_TEST_PG_PORT to its port" >&2; exit 1 ;; \
	esac
	@i=0; until docker exec bobr-test-pg pg_isready -q -h 127.0.0.1 -U postgres; do \
		i=$$((i + 1)); \
		if [ $$i -ge 60 ]; then echo "bobr-test-pg is not ready after 60s" >&2; exit 1; fi; \
		sleep 1; \
	done
	@echo "test Postgres ready on 127.0.0.1:$(BOBR_TEST_PG_PORT)"

clean:
	rm -rf bin
