// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package registry

import (
	"crypto/sha256"
	"encoding/binary"
	"math"
	"math/rand/v2"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// PickVariant picks one of vs by weighted rendezvous hashing: each variant of weight above 0 scores
// -ln(u)/weight, where u in [0, 1) is the first 8 bytes of SHA-256(salt + "\x00" + variant name +
// "\x00" + unit) as a big-endian integer, shifted right 11 and divided by 2^53, or a random number
// per call when unit is empty; the lowest score wins. A unit keeps its variant while the weights
// stay, and a weight change moves units only into or out of the variant whose weight changed. The
// resolver salts with the operation's name; a running experiment salts with its own name. No
// variants means core.DefaultVariant with no settings.
func PickVariant(salt string, vs []core.Variant, unit string) core.Variant {
	if len(vs) == 0 {
		return core.Variant{Name: core.DefaultVariant}
	}
	best, bestScore := vs[0], math.Inf(1)
	for _, v := range vs {
		if v.Weight <= 0 {
			continue
		}
		u := rand.Float64() // no unit key: a new pick per call
		if unit != "" {
			sum := sha256.Sum256([]byte(salt + "\x00" + v.Name + "\x00" + unit))
			u = float64(binary.BigEndian.Uint64(sum[:8])>>11) / (1 << 53)
		}
		if score := -math.Log(u) / float64(v.Weight); score < bestScore {
			best, bestScore = v, score
		}
	}
	return best
}

// namedVariant is the variant called name, whatever its weight. With no variants, only
// core.DefaultVariant exists, with no settings.
func namedVariant(vs []core.Variant, name string) (core.Variant, bool) {
	if len(vs) == 0 {
		return core.Variant{Name: core.DefaultVariant}, name == core.DefaultVariant
	}
	i := slices.IndexFunc(vs, func(v core.Variant) bool { return v.Name == name })
	if i < 0 {
		return core.Variant{}, false
	}
	return vs[i], true
}

// StableVariant is the variant an SDK runs while the gateway is down: the variant named
// core.DefaultVariant when its weight is above 0, else the first variant with the highest weight.
// No variants means core.DefaultVariant with no settings.
func StableVariant(vs []core.Variant) core.Variant {
	if len(vs) == 0 {
		return core.Variant{Name: core.DefaultVariant}
	}
	best := vs[0]
	for _, v := range vs {
		if v.Name == core.DefaultVariant && v.Weight > 0 {
			return v
		}
		if v.Weight > best.Weight {
			best = v
		}
	}
	return best
}
