#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# generate.sh writes gen/, the Go code of the OTLP trace .proto files in this
# folder, with protoc and protoc-gen-go only (no gRPC code). It downloads the
# pinned protoc release for this machine into a temp folder, checks its
# SHA-256, and builds protoc-gen-go at the google.golang.org/protobuf version
# go.mod names. CI does not run it: the output is committed. Run it after a
# change to the .proto files:
#
#   third_party/opentelemetry-proto/generate.sh

set -eu

protoc_version=36.2

cd "$(dirname "$0")"
here=$(pwd)
root=$(cd ../.. && pwd)
go=$("$root/scripts/bootstrap-go.sh")
export GOTOOLCHAIN=local

case "$(uname -s)/$(uname -m)" in
Linux/x86_64) asset=linux-x86_64 sum=121f6c7afe1d4d0e3ea6aab9432038599250134cbf4474cb1167d2c7decd4278 ;;
Linux/aarch64 | Linux/arm64) asset=linux-aarch_64 sum=8b8f18bd2b30346efbc698dd5a73dd7c805f3ef8380f6dfc95c768f3f1852f6a ;;
Darwin/x86_64) asset=osx-x86_64 sum=228cc7add4616cc14ca5e80dee83209d44449a7aee95a914ae748fa374efb078 ;;
Darwin/arm64) asset=osx-aarch_64 sum=9cd98a532c5c5e0c4161314de0225de27e4c8a323917b6ea7b1b714d3ae23466 ;;
*)
	echo "generate.sh: no protoc for $(uname -s)/$(uname -m)" >&2
	exit 1
	;;
esac

work=$(mktemp -d "${TMPDIR:-/tmp}/bobr-protoc.XXXXXX")
trap 'rm -rf "$work"' EXIT INT TERM

zip=protoc-$protoc_version-$asset.zip
curl -fsSL -o "$work/$zip" "https://github.com/protocolbuffers/protobuf/releases/download/v$protoc_version/$zip"
if command -v sha256sum >/dev/null 2>&1; then
	got=$(sha256sum "$work/$zip" | cut -d' ' -f1)
else
	got=$(shasum -a 256 "$work/$zip" | cut -d' ' -f1)
fi
if [ "$got" != "$sum" ]; then
	echo "generate.sh: $zip has SHA-256 $got, want $sum" >&2
	exit 1
fi
unzip -q "$work/$zip" -d "$work/protoc"

# protoc-gen-go at the version go.mod pins.
(cd "$root" && "$go" build -o "$work/protoc-gen-go" google.golang.org/protobuf/cmd/protoc-gen-go)

mod=github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen
rm -rf gen
mkdir gen
"$work/protoc/bin/protoc" \
	--plugin=protoc-gen-go="$work/protoc-gen-go" \
	--proto_path="$here" \
	--go_out=gen \
	--go_opt=module=$mod \
	--go_opt=Mopentelemetry/proto/common/v1/common.proto="$mod/common/v1;commonpb" \
	--go_opt=Mopentelemetry/proto/resource/v1/resource.proto="$mod/resource/v1;resourcepb" \
	--go_opt=Mopentelemetry/proto/trace/v1/trace.proto="$mod/trace/v1;tracepb" \
	--go_opt=Mopentelemetry/proto/collector/trace/v1/trace_service.proto="$mod/collector/trace/v1;coltracepb" \
	opentelemetry/proto/common/v1/common.proto \
	opentelemetry/proto/resource/v1/resource.proto \
	opentelemetry/proto/trace/v1/trace.proto \
	opentelemetry/proto/collector/trace/v1/trace_service.proto
