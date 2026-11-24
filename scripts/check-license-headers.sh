#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# check-license-headers.sh lists every .go, .sh, .sql, .ts and .cs file in the
# repo (git ignored files excepted) that does not start with the Apache-2.0
# header, and exits 1 when there is one. The header is the first two lines,
# after a #! line if there is one, with the comment marker of the language:
#
#   // Copyright 2026 The bobr Authors
#   // SPDX-License-Identifier: Apache-2.0
#
# Go, TypeScript and C# use //, shell uses # and SQL uses --. The year is the
# year the file was created.

set -eu

cd "$(dirname "$0")/.."

git ls-files --cached --others --exclude-standard -- '*.go' '*.sh' '*.sql' '*.ts' '*.cs' | {
	missing=0
	while IFS= read -r f; do
		[ -f "$f" ] || continue
		case "$f" in
		*.go | *.ts | *.cs) c='//' ;;
		*.sh) c='#' ;;
		*.sql) c='--' ;;
		esac
		first=1
		if [ "$(head -c 2 "$f")" = '#!' ]; then
			first=2
		fi
		line1=$(sed -n "${first}p" "$f")
		line2=$(sed -n "$((first + 1))p" "$f")
		ok=1
		case "$line1" in
		"$c Copyright "[0-9][0-9][0-9][0-9]" The bobr Authors") ;;
		*) ok=0 ;;
		esac
		[ "$line2" = "$c SPDX-License-Identifier: Apache-2.0" ] || ok=0
		if [ "$ok" -eq 0 ]; then
			if [ "$missing" -eq 0 ]; then
				echo "missing the Apache-2.0 license header:"
			fi
			echo "  $f"
			missing=1
		fi
	done
	exit "$missing"
}
