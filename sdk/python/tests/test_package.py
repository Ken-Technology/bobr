# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The package as it ships: its version, its py.typed marker and its public names."""

from __future__ import annotations

import re
import sys
from pathlib import Path

import bobr

ROOT = Path(__file__).resolve().parent.parent  # sdk/python
PYPROJECT = ROOT / "pyproject.toml"


def built_version() -> str:
    """The version pyproject.toml builds: its static version, or the __version__ of the file hatchling reads."""
    if sys.version_info >= (3, 11):
        import tomllib

        with PYPROJECT.open("rb") as f:
            data = tomllib.load(f)
        project = data["project"]
        if "version" not in project.get("dynamic", []):
            return project["version"]
        path = data["tool"]["hatch"]["version"]["path"]
    else:  # no tomllib on 3.10: a plain line match on the two keys this file uses
        text = PYPROJECT.read_text(encoding="utf-8")
        static = re.search(r'^version = "([^"]+)"$', text, re.MULTILINE)
        if static:
            return static.group(1)
        found = re.search(r'^\[tool\.hatch\.version\]\npath = "([^"]+)"$', text, re.MULTILINE)
        assert found, "pyproject.toml has neither a version nor [tool.hatch.version] path"
        path = found.group(1)
    found = re.search(r'^__version__ = "([^"]+)"$', (ROOT / path).read_text(encoding="utf-8"), re.MULTILINE)
    assert found, f"{path} sets no __version__"
    return found.group(1)


def test_version_matches_pyproject() -> None:
    assert bobr.__version__ == built_version()
    assert re.fullmatch(r"\d+\.\d+\.\d+([a-z]+\d+)?", bobr.__version__), bobr.__version__


def test_package_is_typed() -> None:
    assert (Path(bobr.__file__).parent / "py.typed").is_file()


def test_public_names_are_exported() -> None:
    for name in bobr.__all__:
        assert hasattr(bobr, name), name
    assert len(set(bobr.__all__)) == len(bobr.__all__)
    added = {
        # 25: scores and outcomes
        "ScoreResult",
        "OutcomeResult",
        "Score",
        # 26: cache and budgets
        "CacheOptions",
        "CacheResult",
        "BudgetMark",
        "BudgetCheck",
        # 27: pick and privacy, tenant keys and picks, the final codes
        "PrivacyNeed",
        "TenantKey",
        "Pick",
        "FINAL_CODES",
        # 28: batch jobs
        "Batch",
        "AsyncBatch",
        "BatchJobHandle",
        "AsyncBatchJobHandle",
        # 29: prompts
        "Prompt",
        "Prompts",
        "AsyncPrompts",
        # 30: evaluate and OCR
        "EvalResult",
        "OcrResult",
    }
    assert added <= set(bobr.__all__), sorted(added - set(bobr.__all__))
