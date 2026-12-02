// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/core"
)

// A route vendor's prompt-cache rules sit inside the route list, which a merge patch replaces whole. So
// `bobr model cache set` reads the model, changes one route vendor's rules and writes the whole spec back
// with expected_version, as `bobr price set` does: a change made meanwhile is never overwritten.
func init() {
	registerLocal(localCommand{
		path: []string{"model", "cache", "set"},
		usage: "model cache set <model> --vendor V [--mode auto|breakpoints|none] [--block N] [--min N] [--ttl D] [--long-ttl D] " +
			"[--max-breakpoints N] [--lookback N] [--readable-at end|first_byte] [--affinity KIND] [--overflow-rpm N] " +
			"[--clear] --reason R [--on-behalf-of X] [--dry-run] [--json]",
		summary: "Change the prompt-cache rules of one route vendor of a model",
		run:     runModelCacheSet,
	})
}

// modelCacheIntFlags are the whole-number rule flags, in the order they are checked.
var modelCacheIntFlags = []string{"block", "min", "max-breakpoints", "lookback", "overflow-rpm"}

// modelCacheRuleFlags are every flag that changes a rule.
var modelCacheRuleFlags = []string{"mode", "block", "min", "ttl", "long-ttl", "max-breakpoints", "lookback",
	"readable-at", "affinity", "overflow-rpm"}

func runModelCacheSet(ctx context.Context, env Env, args []string) int {
	c, _, _ := findLocal([]string{"model", "cache", "set"})
	fs := flag.NewFlagSet("bobr model cache set", flag.ContinueOnError)
	vendor := fs.String("vendor", "", "the route vendor whose rules change")
	mode := fs.String("mode", "", "auto (every block of a finished prompt is cached), breakpoints (only at marked positions) or none")
	ints := map[string]*int{
		"block":           fs.Int("block", 0, "the block size in tokens, in auto mode"),
		"min":             fs.Int("min", 0, "the shortest prefix the vendor caches, in tokens"),
		"max-breakpoints": fs.Int("max-breakpoints", 0, "the most breakpoints a request keeps, in breakpoints mode"),
		"lookback":        fs.Int("lookback", 0, "how many blocks back from a breakpoint the vendor looks for an entry, in breakpoints mode"),
		"overflow-rpm":    fs.Int("overflow-rpm", 0, "calls a minute per affinity key above which the vendor spreads them; 0 for none"),
	}
	ttl := fs.Duration("ttl", 0, "how long the vendor keeps an entry at its default lifetime, in whole seconds (5m)")
	longTTL := fs.Duration("long-ttl", 0, "how long the vendor keeps an entry at its longer lifetime, in whole seconds (1h); 0 for none")
	// A rule flag left out leaves its rule as it is, so the help shows no default for these two.
	fs.Lookup("ttl").DefValue, fs.Lookup("long-ttl").DefValue = "", ""
	readableAt := fs.String("readable-at", "", "when a write becomes readable to other calls: end or first_byte")
	affinity := fs.String("affinity", "", "how a call asks for the replica that holds its cache: prompt_cache_key, header:<name> or none")
	clearRules := fs.Bool("clear", false, "start from empty rules; with no rule flag, remove the rules so the adapter's defaults apply")
	reason := fs.String("reason", "", "why this change is made; it is stored on the change (required)")
	onBehalfOf := fs.String("on-behalf-of", "", catalog.OnBehalfHelp)
	dryRun := fs.Bool("dry-run", false, "check the change and show it, without writing anything")
	jsonOut := fs.Bool("json", false, "print the answer as JSON")
	pos, code, ok := localParse(env, c, fs, args)
	if !ok {
		return code
	}
	if len(pos) != 1 {
		return localUsageError(env, c, fs, "want one model name: bobr model cache set <model> --vendor V [flags]")
	}
	model := pos[0]
	if !core.ValidName(model) {
		return localUsageError(env, c, fs, fmt.Sprintf("%q is not a model name", model))
	}
	given := localGiven(fs)
	if !core.ValidName(*vendor) {
		return localUsageError(env, c, fs, "give --vendor: the route vendor whose rules change")
	}
	ruleFlags := false
	for _, name := range modelCacheRuleFlags {
		ruleFlags = ruleFlags || given[name]
	}
	if !ruleFlags && !*clearRules {
		return localUsageError(env, c, fs, "give a rule flag (--mode, --ttl, ...) or --clear")
	}
	why := strings.TrimSpace(*reason)
	if why == "" {
		return localUsageError(env, c, fs, "give --reason: why this change is made")
	}
	for _, name := range modelCacheIntFlags {
		if v := *ints[name]; v < 0 {
			return localUsageError(env, c, fs, fmt.Sprintf("--%s must be >= 0, got %d", name, v))
		}
	}
	for _, d := range []struct {
		name string
		v    time.Duration
	}{{"ttl", *ttl}, {"long-ttl", *longTTL}} {
		if d.v < 0 {
			return localUsageError(env, c, fs, fmt.Sprintf("--%s must be >= 0, got %s", d.name, d.v))
		}
		if d.v%time.Second != 0 {
			return localUsageError(env, c, fs, fmt.Sprintf("--%s must be whole seconds, got %s", d.name, d.v))
		}
	}

	status, body, err := localSend(ctx, env, localRequest{Method: "GET", Path: priceModelPath(model)})
	if err != nil {
		return localUnreachable(env, err)
	}
	if status >= 400 {
		return localFail(env, *jsonOut, status, body)
	}
	version, spec, err := priceDecodeModel(body)
	if err != nil {
		return priceLocalError(env, *jsonOut, fmt.Sprintf("cannot read model %s: %v", model, err))
	}

	// apply sets the given flags' fields on base.
	apply := func(base core.PromptCacheRules) core.PromptCacheRules {
		if given["mode"] {
			base.Mode = *mode
		}
		for name, field := range map[string]*int{
			"block": &base.BlockTokens, "min": &base.MinTokens, "max-breakpoints": &base.MaxBreakpoints,
			"lookback": &base.LookbackBlocks, "overflow-rpm": &base.OverflowRPM,
		} {
			if given[name] {
				*field = *ints[name]
			}
		}
		if given["ttl"] {
			base.TTLSeconds = int(*ttl / time.Second)
		}
		if given["long-ttl"] {
			base.LongTTLSeconds = int(*longTTL / time.Second)
		}
		if given["readable-at"] {
			base.ReadableAt = *readableAt
		}
		if given["affinity"] {
			base.Affinity = *affinity
		}
		return base
	}
	// adapter is the vendor's adapter, read once, the first time a route vendor has no rules to start from.
	adapter, adapterRead := "", false
	found := false
	for i := range spec.Route {
		for j := range spec.Route[i].Vendors {
			rv := &spec.Route[i].Vendors[j]
			if rv.Vendor != *vendor {
				continue
			}
			found = true
			if *clearRules && !ruleFlags {
				rv.PromptCacheRules = nil // the adapter's defaults apply again
				continue
			}
			var base core.PromptCacheRules
			switch {
			case *clearRules:
			case rv.PromptCacheRules != nil:
				base = *rv.PromptCacheRules
			default:
				if !adapterRead {
					a, code, ok := modelCacheVendorAdapter(ctx, env, *vendor, *jsonOut)
					if !ok {
						return code
					}
					adapter, adapterRead = a, true
				}
				base = *core.DefaultPromptCacheRules(adapter)
			}
			rules := apply(base)
			if err := rules.Validate(); err != nil {
				return localUsageError(env, c, fs, err.Error())
			}
			rv.PromptCacheRules = &rules
		}
	}
	if !found {
		return priceLocalError(env, *jsonOut, fmt.Sprintf("vendor %s is not in the route of model %s", *vendor, model))
	}

	status, body, err = pricePut(ctx, env, model, spec, version, why, strings.TrimSpace(*onBehalfOf), *dryRun)
	if err != nil {
		return localUnreachable(env, err)
	}
	if status >= 400 {
		code := localFail(env, *jsonOut, status, body)
		if status == 409 && !*jsonOut {
			fmt.Fprintf(env.Stderr, "model %s changed while this command ran; run it again\n", model)
		}
		return code
	}
	if *jsonOut {
		localPrintJSON(env.Stdout, body)
		return ExitOK
	}
	var a priceWriteAnswer
	if err := json.Unmarshal(body, &a); err != nil {
		return priceLocalError(env, false, fmt.Sprintf("cannot read the answer: %v", err))
	}
	fmt.Fprintln(env.Stdout, priceWriteLine(model, a, *dryRun))
	return ExitOK
}

// modelCacheVendorAdapter reads a vendor object's adapter. On an error answer or one it cannot read, it prints
// the problem and returns the exit code with ok false.
func modelCacheVendorAdapter(ctx context.Context, env Env, vendor string, jsonOut bool) (adapter string, code int, ok bool) {
	status, body, err := localSend(ctx, env, localRequest{Method: "GET", Path: "/admin/v1/objects/vendor/" + url.PathEscape(vendor)})
	if err != nil {
		return "", localUnreachable(env, err), false
	}
	if status >= 400 {
		return "", localFail(env, jsonOut, status, body), false
	}
	var obj struct {
		Spec struct {
			Adapter string `json:"adapter"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(body, &obj); err != nil {
		return "", priceLocalError(env, jsonOut, fmt.Sprintf("cannot read vendor %s: %v", vendor, err)), false
	}
	return obj.Spec.Adapter, ExitOK, true
}
