#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# check-license-headers.sh lists every .go, .sh, .sql, .ts, .tsx, .js, .mjs, .cs,
# .py, .css, .yaml, .yml, .csproj and .html file, Dockerfile and Makefile in the repo
# (git ignored files excepted) that does not start with the Apache-2.0 header,
# and exits 1 when there is one. It skips web/pnpm-lock.yaml, which pnpm writes.
# It skips third_party/, which holds other projects' files under their own licenses.
# The header is the first two lines, after a #! line if there is one, with the
# comment marker of the language:
#
#   // Copyright 2026 The bobr Authors
#   // SPDX-License-Identifier: Apache-2.0
#
# Go, TypeScript, JavaScript and C# use //; shell, Python, YAML, Dockerfile and
# Makefile use #; SQL uses --. CSS wraps each line in /* and */:
#
#   /* Copyright 2026 The bobr Authors */
#   /* SPDX-License-Identifier: Apache-2.0 */
#
# .csproj and .html files wrap each line in <!-- and -->, and in an .html file
# the header comes right after a first <!doctype html> line:
#
#   <!-- Copyright 2026 The bobr Authors -->
#   <!-- SPDX-License-Identifier: Apache-2.0 -->
#
# JSON, Markdown and SVG files are not checked: JSON has no comments, and docs
# and images are not code. The year is the year the file was created.

set -eu

cd "$(dirname "$0")/.."

git ls-files --cached --others --exclude-standard -- \
	'*.go' '*.sh' '*.sql' '*.ts' '*.tsx' '*.js' '*.mjs' '*.cs' '*.py' '*.css' \
	'*.yaml' '*.yml' '*.csproj' '*.html' \
	'Dockerfile' '*/Dockerfile' 'Makefile' '*/Makefile' \
	':!web/pnpm-lock.yaml' ':!third_party/**' | {
	missing=0
	while IFS= read -r f; do
		[ -f "$f" ] || continue
		end=''
		case "$f" in
		*.go | *.ts | *.tsx | *.js | *.mjs | *.cs) c='//' ;;
		*.sh | *.py | *.yaml | *.yml | Dockerfile | */Dockerfile | Makefile | */Makefile) c='#' ;;
		*.sql) c='--' ;;
		*.css) c='/*' end=' */' ;;
		*.csproj | *.html) c='<!--' end=' -->' ;;
		esac
		first=1
		if [ "$(head -c 2 "$f")" = '#!' ]; then
			first=2
		fi
		case "$f" in
		*.html)
			if [ "$(head -n 1 "$f" | tr '[:upper:]' '[:lower:]')" = '<!doctype html>' ]; then
				first=2
			fi
			;;
		esac
		line1=$(sed -n "${first}p" "$f")
		line2=$(sed -n "$((first + 1))p" "$f")
		ok=1
		case "$line1" in
		"$c Copyright "[0-9][0-9][0-9][0-9]" The bobr Authors$end") ;;
		*) ok=0 ;;
		esac
		[ "$line2" = "$c SPDX-License-Identifier: Apache-2.0$end" ] || ok=0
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
