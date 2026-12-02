// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/core"
)

// A model's route holds a vendor at most once per lane: sync, flex and batch. A flex or batch entry sits
// inside the route list, which a merge patch replaces whole, so `bobr model lane add` and `remove` read the
// model, change one entry and write the whole spec back with the version read, as `bobr price set` does.
// Whether the result is a valid model (a vendor twice in one lane, a bad price) is for bobr's own model
// check: the commands leave it to the PUT. Only a lane price that leaves out a rate the model's price sets is
// refused here, since the model check cannot tell it from a lane meant to be cheap.
func init() {
	registerLocal(localCommand{
		path: []string{"model", "lane", "add"},
		usage: "model lane add MODEL --vendor V --lane flex|batch --tier N [--vendor-model X] [--service-tier S] " +
			"[--price-input P] [--price-output P] [--price-cache-read P] [--price-cache-write P] [--force] " +
			"[--reason R] [--on-behalf-of X] [--dry-run] [--json]",
		summary: "Add a flex or batch entry to a model's route",
		run:     runModelLaneAdd,
	})
	registerLocal(localCommand{
		path:    []string{"model", "lane", "remove"},
		usage:   "model lane remove MODEL --vendor V --lane flex|batch [--reason R] [--on-behalf-of X] [--dry-run] [--json]",
		summary: "Remove a model's flex or batch entry",
		run:     runModelLaneRemove,
	})
}

// laneError is a refusal laneAdd or laneRemove found in the model. The helpers do not know the model's
// name: format has %[1]s where it goes, and named fills it in.
type laneError struct {
	format string
	args   []any
}

func (e laneError) named(model string) string {
	return fmt.Sprintf(e.format, append([]any{model}, e.args...)...)
}

func (e laneError) Error() string { return e.named("MODEL") }

// laneOther reports whether lane is one the commands change: flex or batch, never sync.
func laneOther(lane string) bool { return lane == core.LaneFlex || lane == core.LaneBatch }

// laneAdd returns spec with rv as the last entry of tier tier, counted from 0. An empty rv.VendorModel is
// that of rv.Vendor's sync entry in the tier. The route is copied first, so spec is left as it was. It
// never checks the result for a duplicate: bobr's model check does.
func laneAdd(spec core.ModelSpec, tier int, rv core.RouteVendor) (core.ModelSpec, error) {
	if !laneOther(rv.Lane) {
		return spec, fmt.Errorf("lane %q: only a flex or batch entry is added", rv.Lane)
	}
	if n := len(spec.Route); tier < 0 || tier >= n {
		word := "tiers"
		if n == 1 {
			word = "tier"
		}
		return spec, laneError{"model %[1]s has %[2]d %[3]s: --tier counts from 0", []any{n, word}}
	}
	if rv.VendorModel == "" {
		for _, o := range spec.Route[tier].Vendors {
			if o.Vendor == rv.Vendor && o.LaneOf() == core.LaneSync {
				rv.VendorModel = o.VendorModel
				break
			}
		}
		if rv.VendorModel == "" {
			return spec, laneError{"tier %[2]d of model %[1]s has no sync entry for vendor %[3]s; give --vendor-model", []any{tier, rv.Vendor}}
		}
	}
	route := slices.Clone(spec.Route)
	route[tier].Vendors = append(slices.Clone(route[tier].Vendors), rv)
	spec.Route = route
	return spec, nil
}

// laneRemove returns spec without vendor's entry in lane, from whichever tier holds it, and without a tier that
// is left with no entry. The route is built anew, so spec is left as it was. A sync entry is never removed.
func laneRemove(spec core.ModelSpec, vendor, lane string) (core.ModelSpec, error) {
	if !laneOther(lane) {
		return spec, fmt.Errorf("lane %q: only a flex or batch entry is removed, never a sync one", lane)
	}
	route := make([]core.Tier, 0, len(spec.Route))
	found := false
	for _, t := range spec.Route {
		vs := make([]core.RouteVendor, 0, len(t.Vendors))
		for _, rv := range t.Vendors {
			if rv.Vendor == vendor && rv.LaneOf() == lane {
				found = true
				continue
			}
			vs = append(vs, rv)
		}
		if len(vs) == 0 && len(t.Vendors) > 0 {
			continue // the tier held only this entry
		}
		t.Vendors = vs
		route = append(route, t)
	}
	if !found {
		return spec, laneError{"model %[1]s has no %[2]s entry for vendor %[3]s", []any{lane, vendor}}
	}
	spec.Route = route
	return spec, nil
}

// lanePriceFlags are the flags lane add sets a lane price with, by the price's JSON field.
var lanePriceFlags = map[string]string{"input": "price-input", "output": "price-output", "cache_read": "price-cache-read", "cache_write": "price-cache-write"}

// laneCoversModel checks a lane price, built from the flags given, against the model's price. A lane price
// replaces the model's whole, so a rate the model's price sets and the flags leave out would bill the lane
// at 0, or at another class's rate: such a price is refused.
func laneCoversModel(model string, price core.Price, given map[string]bool, vendor, lane string) error {
	for _, r := range priceRates(price) {
		if r.v == 0 {
			continue
		}
		flag, ok := lanePriceFlags[r.field]
		if !ok {
			return fmt.Errorf("model %s's price sets %s, which lane add cannot set; leave the price flags out, then set the lane's price "+
				"with bobr price set %s --vendor %s --lane %s", model, r.field, model, vendor, lane)
		}
		if !given[flag] {
			return fmt.Errorf("model %s's price sets %s; give --%s too, or leave the price flags out and the lane bills at the model's price",
				model, r.field, flag)
		}
	}
	for _, r := range price.UnitRules {
		if r.PerUnit != 0 {
			return fmt.Errorf("model %s's price sets unit_rules, which lane add cannot set; leave the price flags out, then set the lane's "+
				"price with bobr price set %s --vendor %s --lane %s", model, model, vendor, lane)
		}
	}
	return nil
}

// laneFlags are the flags both commands take.
type laneFlags struct {
	vendor, lane, reason, onBehalfOf *string
	dryRun, jsonOut                  *bool
}

// laneDefine defines the flags both commands take on fs; verb is add or remove, for the default reason.
func laneDefine(fs *flag.FlagSet, verb string) laneFlags {
	return laneFlags{
		vendor:     fs.String("vendor", "", "the entry's vendor; required"),
		lane:       fs.String("lane", "", "the entry's lane: flex or batch; required"),
		reason:     fs.String("reason", "", "why this change is made; it is stored on the change (default: bobr model lane "+verb+" <model>)"),
		onBehalfOf: fs.String("on-behalf-of", "", catalog.OnBehalfHelp),
		dryRun:     fs.Bool("dry-run", false, "check the change and show it, without writing anything"),
		jsonOut:    fs.Bool("json", false, "print the answer as JSON"),
	}
}

// laneModel checks what both commands take, the model name and --vendor and --lane, and returns the
// model. When ok is false, code is the exit code of the usage error it printed.
func laneModel(env Env, c localCommand, fs *flag.FlagSet, f laneFlags, pos []string) (model string, code int, ok bool) {
	bad := func(format string, args ...any) (string, int, bool) {
		return "", localUsageError(env, c, fs, fmt.Sprintf(format, args...)), false
	}
	switch {
	case len(pos) != 1:
		return bad("want one model name: bobr %s MODEL [flags]", strings.Join(c.path, " "))
	case !core.ValidName(pos[0]):
		return bad("%q is not a model name", pos[0])
	case *f.vendor == "":
		return bad("give --vendor, the entry's vendor")
	case !core.ValidName(*f.vendor):
		return bad("--vendor must be a vendor name, got %q", *f.vendor)
	case !laneOther(*f.lane):
		return bad("--lane must be flex or batch, got %q", *f.lane)
	}
	return pos[0], ExitOK, true
}

func runModelLaneAdd(ctx context.Context, env Env, args []string) int {
	c, _, _ := findLocal([]string{"model", "lane", "add"})
	fs := flag.NewFlagSet("bobr model lane add", flag.ContinueOnError)
	f := laneDefine(fs, "add")
	tier := fs.Int("tier", 0, "the route tier the entry joins, counted from 0; required")
	vendorModel := fs.String("vendor-model", "", "the vendor's own id for the model (default: that of the vendor's sync entry in the tier)")
	serviceTier := fs.String("service-tier", "", "the vendor's service tier the entry asks for, such as flex")
	force := fs.Bool("force", false, "accept a lane rate above 1000 USD per million tokens")
	var price core.Price
	rates := []struct {
		name  string
		field *float64
	}{{"price-input", &price.Input}, {"price-output", &price.Output}, {"price-cache-read", &price.CacheRead}, {"price-cache-write", &price.CacheWrite}}
	for _, r := range rates {
		what := strings.ReplaceAll(strings.TrimPrefix(r.name, "price-"), "-", " ")
		fs.Float64Var(r.field, r.name, 0, "this lane's USD per million "+what+" tokens (a lane price replaces the model's whole)")
	}
	pos, code, ok := localParse(env, c, fs, args)
	if !ok {
		return code
	}
	model, code, ok := laneModel(env, c, fs, f, pos)
	if !ok {
		return code
	}
	given := localGiven(fs)
	if !given["tier"] {
		return localUsageError(env, c, fs, "give --tier N, the route tier counted from 0")
	}
	if *tier < 0 {
		return localUsageError(env, c, fs, fmt.Sprintf("--tier counts from 0, got %d", *tier))
	}
	priced := false
	for _, r := range rates {
		if !given[r.name] {
			continue
		}
		if v := *r.field; v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			return localUsageError(env, c, fs, fmt.Sprintf("--%s must be a number >= 0, got %s", r.name, priceNumber(v)))
		} else if v > priceMaxRate && !*force {
			return localUsageError(env, c, fs, priceTooHigh("--"+r.name, v))
		}
		priced = true
	}
	rv := core.RouteVendor{Vendor: *f.vendor, VendorModel: strings.TrimSpace(*vendorModel),
		ServiceTier: strings.TrimSpace(*serviceTier), Lane: *f.lane}
	if priced {
		// A lane's price replaces the model's whole, so one with no rate would make the lane free.
		if !priceHasRate(price) {
			return localUsageError(env, c, fs, "a lane price needs a rate above 0; leave the price flags out and the lane bills at the model's price")
		}
		rv.Price = &price
	}
	return laneWrite(ctx, env, c, model, f, func(spec core.ModelSpec) (core.ModelSpec, error) {
		if rv.Price != nil {
			if err := laneCoversModel(model, spec.Price, given, rv.Vendor, rv.Lane); err != nil {
				return spec, err
			}
		}
		return laneAdd(spec, *tier, rv)
	})
}

func runModelLaneRemove(ctx context.Context, env Env, args []string) int {
	c, _, _ := findLocal([]string{"model", "lane", "remove"})
	fs := flag.NewFlagSet("bobr model lane remove", flag.ContinueOnError)
	f := laneDefine(fs, "remove")
	pos, code, ok := localParse(env, c, fs, args)
	if !ok {
		return code
	}
	model, code, ok := laneModel(env, c, fs, f, pos)
	if !ok {
		return code
	}
	return laneWrite(ctx, env, c, model, f, func(spec core.ModelSpec) (core.ModelSpec, error) { return laneRemove(spec, *f.vendor, *f.lane) })
}

// laneWrite is what both commands do after their checks, in runPriceSet's order: read the model, change
// its spec, write the whole spec back with the version read as an audited change, and print the answer.
func laneWrite(ctx context.Context, env Env, c localCommand, model string, f laneFlags, change func(core.ModelSpec) (core.ModelSpec, error)) int {
	status, body, err := localSend(ctx, env, localRequest{Method: "GET", Path: priceModelPath(model)})
	if err != nil {
		return localUnreachable(env, err)
	}
	if status >= 400 {
		return localFail(env, *f.jsonOut, status, body)
	}
	version, spec, err := priceDecodeModel(body)
	if err != nil {
		return priceLocalError(env, *f.jsonOut, fmt.Sprintf("cannot read model %s: %v", model, err))
	}
	if spec, err = change(spec); err != nil {
		var le laneError
		if errors.As(err, &le) {
			return priceLocalError(env, *f.jsonOut, le.named(model))
		}
		return priceLocalError(env, *f.jsonOut, err.Error())
	}

	why := strings.TrimSpace(*f.reason)
	if why == "" {
		why = "bobr " + strings.Join(c.path, " ") + " " + model
	}
	status, body, err = pricePut(ctx, env, model, spec, version, why, strings.TrimSpace(*f.onBehalfOf), *f.dryRun)
	if err != nil {
		return localUnreachable(env, err)
	}
	if status >= 400 {
		code := localFail(env, *f.jsonOut, status, body)
		if status == 409 && !*f.jsonOut {
			fmt.Fprintf(env.Stderr, "model %s changed while this command ran; run it again\n", model)
		}
		return code
	}
	if *f.jsonOut {
		localPrintJSON(env.Stdout, body)
		return ExitOK
	}
	var a priceWriteAnswer
	if err := json.Unmarshal(body, &a); err != nil {
		return priceLocalError(env, false, fmt.Sprintf("cannot read the answer: %v", err))
	}
	fmt.Fprintln(env.Stdout, priceWriteLine(model, a, *f.dryRun))
	return ExitOK
}
