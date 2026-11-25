# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# The bobr image. Every build step runs on the build machine's platform, and Go
# cross-compiles for the target one, so a multi-arch build needs no emulation:
#
#   docker buildx build --platform linux/amd64,linux/arm64 --build-arg VERSION=1.2.3 .
#
# Each base image is pinned by the digest of its multi-arch index. To move one,
# run `docker buildx imagetools inspect <image:tag>` and copy its Digest line.

# node:24-bookworm-slim
ARG NODE_IMAGE=node:24-bookworm-slim@sha256:dc26ae92c9fb15cf6b1d63e20f0944b2efe0f115b20e00be48fb23fceb061c54
# golang:1.27.4-bookworm
ARG GO_IMAGE=golang:1.27.4-bookworm@sha256:4fa7c968ba93f1635670522dbb01a2c78150443e1385746924566079f36570ea
# gcr.io/distroless/static-debian13:nonroot
ARG RUNTIME_IMAGE=gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
# busybox:1.36.1, the newest stable BusyBox (busybox.net marks 1.37 and 1.38 unstable)
ARG DEMO_IMAGE=busybox:1.36.1@sha256:73aaf090f3d85aa34ee199857f03fa3a95c8ede2ffd4cc2cdb5b94e566b11662

# The web app. This stage copies only web/, without node_modules (.dockerignore
# leaves it out), and hands only /out/ to the Go stage.
FROM --platform=$BUILDPLATFORM $NODE_IMAGE AS web
COPY web/ /src/web/
WORKDIR /src/web
RUN set -eu; \
	mkdir -p /out; \
	pm=$(node -p "require('./package.json').packageManager || ''"); \
	case "$pm" in \
	pnpm@*) ;; \
	*) echo "web/package.json must name pnpm in packageManager, not '$pm'" >&2; exit 1 ;; \
	esac; \
	v=${pm#pnpm@}; \
	npm install -g "pnpm@${v%%+*}"; \
	pnpm install --frozen-lockfile; \
	pnpm build; \
	cp -R static/app /out/app

FROM --platform=$BUILDPLATFORM $GO_IMAGE AS build
ARG TARGETOS TARGETARCH VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN GOTOOLCHAIN=local go mod download
COPY . .
COPY --from=web /out/ web/static/
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH GOTOOLCHAIN=local \
	go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /out/bobr ./cmd/bobr
# The fake vendor, for a first call with no vendor account: compose.yaml runs it
# under the profile "fake". bobr does not run it.
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH GOTOOLCHAIN=local \
	go build -trimpath -ldflags "-s -w" -o /out/fakevendor ./internal/fakevendor/cmd/fakevendor

# The demo image: bobr and the fake vendor on busybox, whose sh and sed run
# examples/demo/setup.sh. deploy/compose.demo.yaml builds it (scripts/demo.sh up);
# it is never released. The build stage already builds fakevendor for the
# release image, so this stage copies both binaries from there.
FROM $DEMO_IMAGE AS demo
COPY --from=build /out/bobr /out/fakevendor /usr/local/bin/
COPY LICENSE NOTICE THIRD_PARTY_NOTICES /usr/share/doc/bobr/
USER 65532:65532

# The image holds bobr and fakevendor, and in /usr/share/doc/bobr the licenses of bobr and
# of the code it bundles. It runs as the distroless nonroot user, whose HOME is
# /home/nonroot: bobr init writes its config file there.
FROM $RUNTIME_IMAGE
COPY --from=build /out/bobr /usr/local/bin/bobr
COPY --from=build /out/fakevendor /usr/local/bin/fakevendor
COPY LICENSE NOTICE THIRD_PARTY_NOTICES /usr/share/doc/bobr/
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/bobr"]
CMD ["serve"]
