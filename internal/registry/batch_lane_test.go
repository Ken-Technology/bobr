// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package registry_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// A sync resolve leaves Resolved.Lane empty, and an empty lane is left out of the JSON the config hash is taken
// over, so every config hash from before the lane field is unchanged. A lane that is set is in the hash.
func TestResolvedLaneKeepsSyncHash(t *testing.T) {
	temp := 0.2
	res := core.Resolved{Operation: "support.reply", Group: "support", Variant: "default", Type: core.TypeChat,
		Settings:  core.Settings{Model: "small-1", MaxTokens: 512, Thinking: core.ThinkingLow, Temperature: &temp},
		ModelName: "small-1", ModelVersion: 3,
		Model: core.ModelSpec{Types: []core.OperationType{core.TypeChat}, Price: core.Price{Input: 1, Output: 2},
			Route: []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "s1"}}}}},
		Vendors: map[string]core.VendorEndpoint{"fake-a": {Adapter: "openai", BaseURL: "https://api.example.com/v1"}}}

	sync := registry.ConfigHash(&res)

	// The same value with a lane set, then the lane cut out of its JSON: the JSON a resolve had before the field.
	flex := res
	flex.Lane = core.LaneFlex
	data, err := json.Marshal(flex)
	if err != nil {
		t.Fatal(err)
	}
	const laneKey = `,"lane":"flex"`
	if strings.Count(string(data), laneKey) != 1 {
		t.Fatalf("the JSON holds %q %d times: %s", laneKey, strings.Count(string(data), laneKey), data)
	}
	before := strings.Replace(string(data), laneKey, "", 1)
	sum := sha256.Sum256([]byte(before))
	if want := hex.EncodeToString(sum[:8]); sync != want {
		t.Errorf("hash with lane \"\" = %s, want %s, the hash of the JSON without a lane key", sync, want)
	}
	if strings.Contains(before, `"lane"`) {
		t.Fatalf("a lane key is left after cutting the resolve's own: %s", before)
	}
	if got := registry.ConfigHash(&flex); got == sync {
		t.Errorf("a flex resolve has the sync resolve's hash %s; the lane must be in the hash", got)
	}
}
