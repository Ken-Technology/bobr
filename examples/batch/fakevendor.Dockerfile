# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# The fake vendor alone, for the batch demo (compose.yaml next to this file). It answers like OpenAI and
# Anthropic, their batch APIs included, and with no -key it takes any key. Build it from the repo root:
#
#   docker build -f examples/batch/fakevendor.Dockerfile .
#
# The base images are the ones the root Dockerfile pins, by the digest of their multi-arch index.

# golang:1.27.4-bookworm
ARG GO_IMAGE=golang:1.27.4-bookworm@sha256:4fa7c968ba93f1635670522dbb01a2c78150443e1385746924566079f36570ea
# gcr.io/distroless/static-debian13:nonroot
ARG RUNTIME_IMAGE=gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5

FROM --platform=$BUILDPLATFORM $GO_IMAGE AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN GOTOOLCHAIN=local go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH GOTOOLCHAIN=local \
	go build -trimpath -ldflags "-s -w" -o /out/fakevendor ./internal/fakevendor/cmd/fakevendor

FROM $RUNTIME_IMAGE
COPY --from=build /out/fakevendor /usr/local/bin/fakevendor
COPY LICENSE NOTICE THIRD_PARTY_NOTICES /usr/share/doc/bobr/
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/fakevendor"]
