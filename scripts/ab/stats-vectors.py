# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# stats-vectors.py writes the reference values the Go tests of internal/ab/stats check against. It
# computes them in float64 with numpy and scipy, straight from the formulas, and shares no code with
# the Go side: a ratio's variance comes from two passes over the per-unit values, not from the sums
# the Go code reads. Every sum is exactly rounded (math.fsum), so a numpy upgrade changes no digit.
# Run it from the repo root:
#
#   uv run --no-project --with numpy --with scipy python scripts/ab/stats-vectors.py \
#     > internal/ab/stats/testdata/vectors.json
#
# Add --with gbstats to also check variance_of_ratios and the half-widths against GrowthBook; the
# largest relative difference goes to stderr. gbstats 0.8.0 on PyPI is older than commit 624063e and
# has no one-sided half-width, which the check then skips and names.
#
# The fixed, equivalence and units-needed vectors are written from the formulas, not from the Go code:
# the fixed half-width takes its quantile from scipy.stats.norm.ppf (the Go code uses math.Erfinv), and
# the units still needed come from a closed form (fixed) or a root on the reals (sequential), where the
# Go code doubles and bisects over whole numbers.
#
# Sources: the delta method for a ratio (Deng et al., KDD 2018; GrowthBook variance_of_ratios); the
# asymptotic confidence sequences (Waudby-Smith et al., Annals of Statistics 2024, equations 9 and 134;
# GrowthBook sequential_interval_halfwidth and sequential_interval_halfwidth_one_sided, packages/stats at
# commit 624063e); the multinomial Bayes factor (Lindon and Malek, NeurIPS 2022).
#
# One difference from the task's text, where GrowthBook wins: the one-sided half-width tunes rho at
# 2 * alpha (GrowthBook's sequential_rho with two_sided=False), not at alpha as the two-sided one does.

import json
import math
import sys

import numpy as np
from scipy.optimize import brentq
from scipy.special import gammaln
from scipy.stats import norm


def unit_values(n, seed, scale, skew):
    """Deterministic per-unit (x, y), with no RNG whose stream could change between numpy versions."""
    i = np.arange(1, n + 1, dtype=np.float64)
    u = np.mod(i * 0.6180339887498949 + seed, 1.0)
    v = np.mod(i * 0.7548776662466927 + seed / 2, 1.0)
    y = 1.0 + np.floor(v * 3.0)  # 1 to 3 calls per unit
    x = scale * y * (0.5 + u) ** skew
    return x, y


def fsum(a):
    """An exactly rounded sum, so the file is the same whatever numpy's summation order."""
    return math.fsum(a.tolist())


def ratio_case(x, y):
    x, y = np.asarray(x, dtype=np.float64), np.asarray(y, dtype=np.float64)
    n = len(x)
    sums = {"n": n, "sum_x": fsum(x), "sum_y": fsum(y), "sum_xx": fsum(x * x), "sum_yy": fsum(y * y), "sum_xy": fsum(x * y)}
    has_mean, ok = sums["sum_y"] > 0, sums["sum_y"] > 0 and n >= 2
    mean = sums["sum_x"] / sums["sum_y"] if has_mean else None
    var = None
    if ok:
        # Two passes over the units: deviations from the means, not the sums the Go code reads.
        dx, dy = x - fsum(x) / n, y - fsum(y) / n
        sxx, syy, sxy = fsum(dx * dx) / (n - 1), fsum(dy * dy) / (n - 1), fsum(dx * dy) / (n - 1)
        ybar = fsum(y) / n
        var = max(0.0, (sxx - 2 * mean * sxy + mean * mean * syy) / (n * ybar * ybar))
    return {"sums": sums, "has_mean": bool(has_mean), "mean": mean, "ok": bool(ok), "var": var}


def rho(alpha, n_star):
    return np.sqrt((-2 * np.log(alpha) + np.log(-2 * np.log(alpha) + 1)) / n_star)


def seq(v, n, alpha, n_star):
    r = rho(alpha, n_star)
    return float(np.sqrt(v * n) * np.sqrt(2 * (n * r**2 + 1) * np.log(np.sqrt(n * r**2 + 1) / alpha) / (n * r) ** 2))


def seq_one_sided(v, n, alpha, n_star):
    r = rho(2 * alpha, n_star)  # GrowthBook: sequential_rho(alpha, n_star, two_sided=False)
    return float(np.sqrt(v * n) * np.sqrt(2 * (n * r**2 + 1) / (n * r) ** 2 * np.log(1 + np.sqrt(n * r**2 + 1) / (2 * alpha))))


def split(n, p):
    n, a = np.asarray(n, dtype=np.float64), 100 * np.asarray(p, dtype=np.float64)
    log_b = lambda v: np.sum(gammaln(v)) - gammaln(np.sum(v))
    return float(np.exp(log_b(a + n) - log_b(a) - np.sum(n * np.log(p))))


def fixed(v, alpha):
    """The fixed half-width: z(1 - alpha/2) * sqrt(v), valid when read once."""
    return float(norm.ppf(1 - alpha / 2) * np.sqrt(v))


def equivalent(low, high, mde):
    """The whole relative interval lies inside [-mde, +mde]; mde 0 means not set."""
    return bool(mde > 0 and -mde <= low and high <= mde)


def needed(d, v, n, alpha, n_star, is_fixed):
    """Units per arm at which the half-width falls under |d|, with Var = v * n / m at m units per arm and
    N = 2m. (0, True) when 10 n is not enough; (0, False) when d or n is 0. The half-width falls as m grows."""
    if d == 0 or n == 0:
        return 0, False
    target = abs(d)

    def h(m):
        return fixed(v * n / m, alpha) if is_fixed else seq(v * n / m, 2 * m, alpha, n_star)

    if h(10 * n) >= target:
        return 0, True
    if h(n) < target:
        return n, False
    if is_fixed:
        # z * sqrt(v n / m) < |d|  <=>  m > z^2 v n / d^2
        m = math.floor(norm.ppf(1 - alpha / 2) ** 2 * v * n / d**2) + 1
    else:
        m = math.floor(brentq(lambda m: h(m) - target, n, 10 * n, xtol=1e-9, rtol=1e-15)) + 1
    # The smallest whole m, checked on both sides; a case this close to the edge is a bad vector.
    while h(m) >= target:
        m += 1
    while m - 1 >= n and h(m - 1) < target:
        m -= 1
    for k in (m - 1, m):
        if k >= n and abs(h(k) - target) <= 1e-9 * target:
            sys.exit(f"needed{(d, v, n, alpha, n_star, is_fixed)}: the half-width at {k} is within 1e-9 of |d|")
    return int(m), False


ratio = [
    ratio_case([0.004], [1.0]),                         # n = 1: a mean, no interval
    ratio_case([0.0, 0.0, 0.0], [0.0, 0.0, 0.0]),       # sum_y = 0: no mean
    ratio_case([0.2] * 5, [1.0] * 5),                   # a constant arm: variance 0
    ratio_case([0.001, 0.003], [1.0, 1.0]),             # n = 2
    ratio_case(*unit_values(1000, 0.1, 0.004, 1.0)),    # cost per call, 1 to 3 calls per unit
    ratio_case(*unit_values(990, 0.3, 0.0004, 1.0)),
    ratio_case(*unit_values(500, 0.7, 1.0, 4.0)),       # a skewed arm
    ratio_case(*unit_values(20000, 0.9, 300.0, 2.0)),   # latency, large n
    ratio_case([1.0, 0.0, 0.0, 1.0, 0.0], [1.0, 1.0, 1.0, 1.0, 1.0]),  # a rate
    ratio_case([5.0, 1.0, 0.0], [1.0, 2.0, 3.0]),       # x falls as y grows
]

seq_grid = [(1.0, 1000, 0.05, 5000), (1.0, 10, 0.05, 5000), (2.5e-7, 2000, 0.05, 5000), (0.3, 100000, 0.05, 5000),
            (1.0, 1000000, 0.025, 20000), (4e-3, 50, 0.025, 5000), (1.0, 5000, 0.025, 20000), (12.0, 20000, 0.05, 20000),
            (1.0, 1000, 0.025, 5000)]

split_cases = [([1010, 990], [0.5, 0.5]), ([1791, 209], [0.9, 0.1]), ([1194, 990], [0.5, 0.5]),
               ([340, 330, 330], [1 / 3, 1 / 3, 1 / 3]), ([400, 300, 300], [1 / 3, 1 / 3, 1 / 3]),
               ([510, 240, 250], [0.5, 0.25, 0.25]), ([951, 49], [0.95, 0.05]), ([5000, 5200], [0.5, 0.5])]

fixed_grid = [(1.0, 0.05), (1.0, 0.025), (2.5e-7, 0.05), (0.3, 0.025), (1.3e-5, 0.05), (12.0, 0.025), (4e-3, 0.0125),
              (1.0, 0.2)]

equivalent_cases = [(-0.03, 0.02, 0.05), (-0.05, 0.05, 0.05), (-0.051, 0.02, 0.05), (-0.02, 0.0501, 0.05), (-0.2, 0.2, 0.05),
                    (0.06, 0.08, 0.05), (-0.01, 0.01, 0.0), (-0.001, 0.004, 0.01)]

# (d, v, n, alpha, n_star, fixed): both modes at alpha 0.05 and 0.025, over 10x in each mode, d 0, n 0, and a
# case already under |d| at n.
needed_grid = [(-0.0005, 1.2e-7, 500, 0.05, 5000, False), (-0.0005, 1.2e-7, 500, 0.05, 5000, True),
               (0.008, 1.333e-5, 500, 0.025, 20000, False), (0.008, 1.333e-5, 500, 0.025, 20000, True),
               (0.02, 3.1e-4, 1010, 0.05, 2000, False), (-0.0031, 2.2e-6, 990, 0.025, 5000, True),
               (1e-4, 1e-5, 1000, 0.05, 5000, False), (1e-4, 1e-5, 100, 0.05, 5000, True),
               (0.0, 1e-5, 1000, 0.05, 5000, False), (0.01, 1e-5, 0, 0.05, 5000, True),
               (1.0, 0.01, 1000, 0.05, 5000, False)]

out = {
    "ratio": ratio,
    "seq": [{"v": v, "n": n, "alpha": a, "n_star": s, "h": seq(v, n, a, s)} for v, n, a, s in seq_grid],
    "seq_one_sided": [{"v": v, "n": n, "alpha": a, "n_star": s, "h": seq_one_sided(v, n, a, s)} for v, n, a, s in seq_grid],
    "split": [{"n": n, "p": p, "bf": split(n, p)} for n, p in split_cases],
    "fixed": [{"v": v, "alpha": a, "h": fixed(v, a)} for v, a in fixed_grid],
    "equivalent": [{"low": lo, "high": hi, "mde": m, "ok": equivalent(lo, hi, m)} for lo, hi, m in equivalent_cases],
    "needed": [dict(zip(("d", "v", "n", "alpha", "n_star", "fixed", "units", "over10x"), (*c, *needed(*c)))) for c in needed_grid],
}

def gbstats_check():
    """Checks the vectors against GrowthBook's own functions, each one gbstats has (older releases lack the one-sided one)."""
    try:
        from gbstats import utils
        from gbstats.frequentist import tests
    except ImportError:
        return

    def gb(module, name):
        f = getattr(module, name, None)
        if f is None:
            print(f"gbstats: this release has no {name}; not checked", file=sys.stderr)
        else:
            checked.append(name)
        return f

    worst, checked = 0.0, []
    if variance_of_ratios := gb(utils, "variance_of_ratios"):
        for c in ratio:
            if c["ok"] and c["var"] > 0:
                s, n = c["sums"], c["sums"]["n"]
                xbar, ybar = s["sum_x"] / n, s["sum_y"] / n
                sxx, syy = (s["sum_xx"] - n * xbar * xbar) / (n - 1), (s["sum_yy"] - n * ybar * ybar) / (n - 1)
                sxy = (s["sum_xy"] - n * xbar * ybar) / (n - 1)
                v = variance_of_ratios(xbar, sxx, ybar, syy, sxy) / n  # GrowthBook's is per unit
                worst = max(worst, abs(v - c["var"]) / c["var"])
    for key, name in (("seq", "sequential_interval_halfwidth"), ("seq_one_sided", "sequential_interval_halfwidth_one_sided")):
        if f := gb(tests, name):
            for c in out[key]:
                worst = max(worst, abs(f(c["v"] * c["n"], c["n"], c["n_star"], c["alpha"]) - c["h"]) / c["h"])
    if checked:
        print(f"gbstats: checked {', '.join(checked)}; largest relative difference {worst:.3g}", file=sys.stderr)


gbstats_check()

# One case per line, so a diff of two runs reads case by case.
lines = []
for key, cases in out.items():
    body = ",\n".join("  " + json.dumps(c) for c in cases)
    lines.append(f' "{key}": [\n{body}\n ]')
print("{\n" + ",\n".join(lines) + "\n}")
