#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# third-party-notices.sh writes THIRD_PARTY_NOTICES at the repo root: the
# licenses of the code the bobr binary bundles. One section per component,
# sorted by name, with its name, version, license and the full text of its
# license files (LICENSE*, LICENCE*, COPYING* and NOTICE* at its root):
#
#   - the Go standard library, from the Go of scripts/bootstrap-go.sh;
#   - every module the binary links on the release targets, linux and darwin on
#     amd64 and arm64, the main module left out;
#   - every package in the web app's production dependencies, which the
#     binary embeds.
#
# A component with no license file is an error. The output is the same on
# every run and machine. Run it after a change to go.mod or web/package.json:
#
#   make notices

set -eu

cd "$(dirname "$0")/.."
go=$(./scripts/bootstrap-go.sh)
export GOTOOLCHAIN=local

work=$(mktemp -d "${TMPDIR:-/tmp}/bobr-notices.XXXXXX")
trap 'rm -rf "$work"' EXIT INT TERM

tab=$(printf '\t')

# One line per component: name, version, license and folder, split by tabs.
# A Go component's license is "-": it is read from its license files below.
"$go" mod download
printf 'Go standard library\t%s\t-\t%s\n' "$("$go" env GOVERSION)" "$("$go" env GOROOT)" >"$work/components"
for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do
	GOOS=${target%/*} GOARCH=${target#*/} "$go" list -deps \
		-f '{{with .Module}}{{if not .Main}}{{.Path}}{{"\t"}}{{.Version}}{{"\t-\t"}}{{.Dir}}{{end}}{{end}}' ./cmd/bobr
done | sed '/^$/d' | LC_ALL=C sort -u >>"$work/components"

# pnpm prints {"<license>": [{"name", "versions": [...], "paths": [...]}, ...]},
# where versions[i] is installed at paths[i].
(cd web && pnpm install --frozen-lockfile >&2 && pnpm licenses list --prod --json) >"$work/pnpm.json"
node -e '
const byLicense = JSON.parse(require("fs").readFileSync(process.argv[1], "utf8"));
for (const [license, pkgs] of Object.entries(byLicense)) {
	for (const p of pkgs) {
		if (!Array.isArray(p.versions) || !Array.isArray(p.paths) || p.versions.length !== p.paths.length) {
			throw new Error("pnpm licenses list: unexpected JSON for " + p.name);
		}
		p.versions.forEach((v, i) => console.log([p.name, v, p.license || license, p.paths[i]].join("\t")));
	}
}
' "$work/pnpm.json" >>"$work/components"

# has tells whether $text holds $1, ignoring case.
has() { printf '%s' "$text" | grep -qiF "$1"; }

# license_of prints the license names the texts in file $1 match, joined by
# " AND ", or nothing when none matches.
license_of() {
	text=$(tr -s ' \t\r\n' '    ' <"$1")
	names=
	if has 'Permission is hereby granted, free of charge'; then names="$names AND MIT"; fi
	if has 'Apache License' && has 'Version 2.0'; then names="$names AND Apache-2.0"; fi
	if has 'Redistribution and use in source and binary forms'; then
		if has 'Neither the name'; then names="$names AND BSD-3-Clause"; else names="$names AND BSD-2-Clause"; fi
	fi
	if has 'Permission to use, copy, modify, and/or distribute'; then names="$names AND ISC"; fi
	if has 'Mozilla Public License' && has 'Version 2.0'; then names="$names AND MPL-2.0"; fi
	printf '%s' "${names# AND }"
}

out=$work/THIRD_PARTY_NOTICES
cat >"$out" <<'EOF'
THIRD-PARTY NOTICES

bobr is licensed under the Apache License 2.0, in LICENSE. The bobr binary, and
the image and archives that ship it, also hold the code of the components below:
the Go standard library, the Go modules bobr links and the packages of the web
app it embeds. Each section names one component, its version and its license,
then gives the full text of its license files. scripts/third-party-notices.sh
writes this file; do not edit it by hand.
EOF

LC_ALL=C sort -t "$tab" -k1,1 -k2,2 -u "$work/components" | while IFS="$tab" read -r name version license dir; do
	# read takes the tabs around an empty field as one, which shifts the fields
	# after it and leaves dir empty, and cd "" stays in the repo root.
	if [ -z "$dir" ] || [ ! -d "$dir" ]; then
		echo "third-party-notices: $name $version has no folder, or a field of its line is empty" >&2
		exit 1
	fi
	files=$(cd "$dir" && find . -maxdepth 1 -type f \( -iname 'LICENSE*' -o -iname 'LICENCE*' -o -iname 'COPYING*' -o -iname 'NOTICE*' \) | sed 's|^\./||' | LC_ALL=C sort)
	if [ -z "$files" ]; then
		echo "third-party-notices: $name $version has no LICENSE, LICENCE, COPYING or NOTICE file" >&2
		exit 1
	fi
	# Each file's text with CRs and trailing blank lines dropped, files apart
	# by one blank line.
	printf '%s\n' "$files" | {
		sep=
		while IFS= read -r f; do
			printf '%s' "$sep"
			sep='
'
			printf -- '--- %s ---\n\n' "$f"
			awk '{ sub(/\r$/, "") } /^[[:space:]]*$/ { blank = blank "\n"; next } { printf "%s%s\n", blank, $0; blank = "" }' "$dir/$f"
		done
	} >"$work/texts"
	if [ "$license" = - ]; then
		license=$(license_of "$work/texts")
		if [ -z "$license" ]; then
			echo "third-party-notices: cannot tell the license of $name $version from its license files; add it to license_of in $0" >&2
			exit 1
		fi
	fi
	{
		printf '\n================================================================================\n\n'
		printf 'Component: %s\nVersion: %s\nLicense: %s\n\n' "$name" "$version" "$license"
		cat "$work/texts"
	} >>"$out"
done

mv "$out" THIRD_PARTY_NOTICES
echo "third-party-notices: wrote THIRD_PARTY_NOTICES ($(grep -c '^Component: ' THIRD_PARTY_NOTICES) components)" >&2
