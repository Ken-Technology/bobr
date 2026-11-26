#!/usr/bin/env bash
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# release-python.sh builds the Python SDK in sdk/python, a wheel and an sdist,
# into dist/python/ and checks them before they go to PyPI. Run it from the
# repo root, with no argument for a dry run, or with the release tag:
#
#   scripts/release-python.sh
#   scripts/release-python.sh sdk/python/v0.1.0
#
# It prints one line per check and stops at the first one that fails, naming
# it. dist/python/SHA256SUMS lists the SHA-256 of the wheel and the sdist, as
# sha256sum writes it. .github/workflows/release-python.yml runs it.

set -euo pipefail

if [ "$#" -gt 1 ]; then
	echo "usage: $0 [sdk/python/v<version>]" >&2
	exit 2
fi
tag=${1:-}

cd "$(dirname "$0")/.."
uv=$PWD/scripts/uv.sh
out=dist/python
check_env=$out/.venv-check

ok() { echo "release-python: ok: $*"; }
fail() {
	echo "release-python: FAILED: $*" >&2
	exit 1
}

rm -rf "$out"
mkdir -p "$out"
trap 'rm -rf "$check_env"' EXIT

"$uv" build --no-sources --out-dir "$out" sdk/python >&2 || fail "build: uv build of sdk/python failed"
shopt -s nullglob
wheels=("$out"/*.whl)
sdists=("$out"/*.tar.gz)
shopt -u nullglob
[ "${#wheels[@]}" -eq 1 ] || fail "build: $out holds ${#wheels[@]} wheels, not 1"
[ "${#sdists[@]}" -eq 1 ] || fail "build: $out holds ${#sdists[@]} sdists, not 1"
wheel=${wheels[0]}
sdist=${sdists[0]}
ok "build: $(basename "$wheel") and $(basename "$sdist")"

# The checks of the two archives, with the standard library only. Each prints
# its line, or the failure and exits 1; the version goes to standard output.
version=$("$uv" run --no-project --quiet python -I - "$wheel" "$sdist" "$tag" sdk/python/bobr/__init__.py <<'EOF'
import email.parser
import re
import sys
import tarfile
import zipfile

wheel_path, sdist_path, tag, init_path = sys.argv[1:]


def ok(line):
    print(f"release-python: ok: {line}", file=sys.stderr, flush=True)


def fail(line):
    print(f"release-python: FAILED: {line}", file=sys.stderr, flush=True)
    sys.exit(1)


wheel = zipfile.ZipFile(wheel_path)
names = wheel.namelist()
metas = [n for n in names if re.fullmatch(r"bobr-[^/]+\.dist-info/METADATA", n)]
if len(metas) != 1:
    fail(f"version: the wheel holds {len(metas)} METADATA files, not 1")
meta = email.parser.Parser().parsestr(wheel.read(metas[0]).decode())
version = meta.get("Version", "")
if meta.get("Name") != "bobr" or not version:
    fail(f"version: the wheel's metadata names {meta.get('Name')!r} {version!r}, not bobr and a version")
ok(f"version: the wheel is bobr {version}")

if tag and tag != f"sdk/python/v{version}":
    fail(f"version: the tag is {tag}, but the wheel is version {version}: tag sdk/python/v{version}")
ok(f"version: the tag {tag} names it" if tag else "version: no tag given (a dry run)")

with open(init_path, encoding="utf-8") as f:
    found = re.findall(r'^__version__ = "([^"]*)"$', f.read(), re.MULTILINE)
if found != [version]:
    fail(f"version: {init_path} sets __version__ to {found}, not {version}")
ok(f"version: bobr.__version__ is {version}")

dist_info = f"bobr-{version}.dist-info/"
stray = [n for n in names if not (n.startswith("bobr/") or n.startswith(dist_info))]
if stray:
    fail(f"wheel files: outside bobr/ and {dist_info}: {', '.join(stray)}")
caches = [n for n in names if "__pycache__/" in n or n.endswith((".pyc", ".pyo"))]
if caches:
    fail(f"wheel files: caches in the wheel: {', '.join(caches)}")
for needed in ("bobr/__init__.py", "bobr/py.typed", f"{dist_info}licenses/LICENSE"):
    if needed not in names:
        fail(f"wheel files: the wheel lacks {needed}")
ok(f"wheel files: {len(names)} files, all under bobr/ and {dist_info}, with py.typed and the license")

requires = meta.get_all("Requires-Dist") or []
if requires != ["httpx<1,>=0.27"]:
    fail(f"dependencies: Requires-Dist is {requires}, not exactly ['httpx<1,>=0.27']")
ok("dependencies: httpx<1,>=0.27 and nothing else")

top = f"bobr-{version}/"
with tarfile.open(sdist_path) as sdist:
    members = sdist.getmembers()
bad = []
for m in members:
    parts = m.name.split("/")
    name = parts[-1]
    if not m.name.startswith(top) and m.name != top.rstrip("/"):
        bad.append(f"{m.name} (outside {top})")
    elif not (m.isfile() or m.isdir()):
        bad.append(f"{m.name} (not a file or a folder)")
    elif "tests" in parts or "test" in parts or name.startswith("test_") or name == "conftest.py":
        bad.append(f"{m.name} (a test)")
    elif {"__pycache__", ".pytest_cache", ".ruff_cache", ".mypy_cache", ".venv"} & set(parts) or name.endswith(".pyc"):
        bad.append(f"{m.name} (a cache)")
    elif name.endswith(".lock") or name in ("uv.lock", "poetry.lock", "pdm.lock", "Pipfile.lock"):
        bad.append(f"{m.name} (a lock file)")
if bad:
    fail(f"sdist files: {', '.join(bad)}")
for needed in ("pyproject.toml", "README.md", "LICENSE", "PKG-INFO", "bobr/__init__.py"):
    if top + needed not in {m.name for m in members}:
        fail(f"sdist files: the sdist lacks {top}{needed}")
ok(f"sdist files: {len(members)} files, all under {top}, no test, cache or lock file")

print(version)
EOF
) || exit 1 # the check that failed printed its line
[ -n "$version" ] || fail "version: the archive checks printed no version"

# The wheel in a fresh virtual environment: it installs with httpx from the
# index, and imports with the version it was built as.
"$uv" venv --quiet "$check_env" || fail "install: uv venv $check_env failed"
"$uv" pip install --quiet --python "$check_env/bin/python" "$wheel" ||
	fail "install: uv pip install of $(basename "$wheel") failed"
got=$("$check_env/bin/python" -I -c "import bobr; print(bobr.__version__)") ||
	fail "install: import bobr failed in the fresh environment"
[ "$got" = "$version" ] || fail "install: the installed bobr prints version $got, not $version"
ok "install: the wheel installs in a fresh environment and bobr.__version__ prints $got"
rm -rf "$check_env"

(cd "$out" && sha256sum "$(basename "$wheel")" "$(basename "$sdist")" >SHA256SUMS && sha256sum --check --quiet SHA256SUMS) ||
	fail "checksums: sha256sum failed"
ok "checksums: $out/SHA256SUMS"
cat "$out/SHA256SUMS"
