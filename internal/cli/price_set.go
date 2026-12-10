// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/core"
)

// A price lives on the model object, and a price may sit inside the route list, which a merge
// patch replaces whole. So a price change reads the model and writes the whole spec back with
// expected_version: a change made meanwhile is never overwritten. That is two requests, so
// `bobr price set` is a local command.
func init() {
	registerLocal(localCommand{
		path: []string{"price", "set"},
		usage: "price set <model> [--vendor V] [--lane L] [--input N] [--cache-read N] [--cache-write N] [--cache-write-long N] " +
			"[--reasoning N] [--output N] [--audio-input N] [--image-input N] [--audio-output N] [--image-output N] " +
			"[--per-unit N] [--unit-kind K] [--unit-name S] [--rule 'k=v,k=v:N']... [--included] [--source-url U] [--as-of D] [--clear] [--force] " +
			"[--reason R] [--on-behalf-of X] [--dry-run] [--json]",
		summary: "Change a model's price, or one route vendor's",
		run:     runPriceSet,
	})
}

// priceMaxRate is the highest token rate, in USD per million tokens, a price takes without --force.
// No chat model costs near it: a rate above it is nearly always a price per thousand typed as per million.
const priceMaxRate = 1000

// priceMaxRules is the most unit rules a price holds, as the registry checks it.
const priceMaxRules = 32

// priceRate is one rate of a price, by its JSON field name.
type priceRate struct {
	field string
	v     float64
	token bool // a rate per million tokens; per_unit is not
}

// priceRates are a price's rates in the contract's order.
func priceRates(p core.Price) []priceRate {
	return []priceRate{
		{"input", p.Input, true}, {"cache_read", p.CacheRead, true}, {"cache_write", p.CacheWrite, true},
		{"cache_write_long", p.CacheWriteLong, true}, {"reasoning", p.Reasoning, true}, {"output", p.Output, true},
		{"audio_input", p.AudioInput, true}, {"image_input", p.ImageInput, true},
		{"audio_output", p.AudioOutput, true}, {"image_output", p.ImageOutput, true},
		{"per_unit", p.PerUnit, false},
	}
}

// priceHasRate reports whether a price sets what a call costs: a rate other than 0, a unit rule's per_unit, or
// included. A route vendor's price with none would make that vendor's calls free by accident, because it replaces
// the model's price whole; an included price says they are paid for.
func priceHasRate(p core.Price) bool {
	if p.Included {
		return true
	}
	for _, r := range priceRates(p) {
		if r.v != 0 {
			return true
		}
	}
	for _, r := range p.UnitRules {
		if r.PerUnit != 0 {
			return true
		}
	}
	return false
}

// priceRuleFlag is --rule, which repeats: each value, in the order given.
type priceRuleFlag []string

func (f *priceRuleFlag) String() string { return strings.Join(*f, " ") }

func (f *priceRuleFlag) Set(v string) error {
	*f = append(*f, v)
	return nil
}

// priceParseRule reads one --rule value, k=v[,k=v...]:<USD per unit>. It splits at the last ':', so a
// fact may hold one. Each key and value is trimmed, valid UTF-8, non-empty and at most core.MaxFactLen
// characters, as the server counts them, a key is given once, and the price is a number of 0 or more.
// The server checks the keys are facts.
func priceParseRule(v string) (core.UnitRule, error) {
	bad := fmt.Errorf("--rule %q: want k=v[,k=v...]:<USD per unit>", v)
	i := strings.LastIndex(v, ":")
	if i < 0 {
		return core.UnitRule{}, bad
	}
	perUnit, err := strconv.ParseFloat(strings.TrimSpace(v[i+1:]), 64)
	if err != nil || perUnit < 0 || math.IsNaN(perUnit) || math.IsInf(perUnit, 0) {
		return core.UnitRule{}, bad
	}
	when := map[string]string{}
	for _, pair := range strings.Split(v[:i], ",") {
		k, fact, ok := strings.Cut(pair, "=")
		k, fact = strings.TrimSpace(k), strings.TrimSpace(fact)
		if _, dup := when[k]; !ok || dup || !priceFactText(k) || !priceFactText(fact) {
			return core.UnitRule{}, bad
		}
		when[k] = fact
	}
	return core.UnitRule{When: when, PerUnit: perUnit}, nil
}

// priceFactText reports whether s is a key or value a rule may hold: valid UTF-8, which JSON would
// otherwise change, of 1 to core.MaxFactLen characters.
func priceFactText(s string) bool {
	n := utf8.RuneCountInString(s)
	return utf8.ValidString(s) && n >= 1 && n <= core.MaxFactLen
}

// priceNumber prints a rate as the price commands do.
func priceNumber(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// priceTooHigh is the problem with a token rate above priceMaxRate: "<name> <value> is above ...".
func priceTooHigh(name string, v float64) string {
	return fmt.Sprintf("%s %s is above %d USD per million tokens; pass --force if that is right", name, priceNumber(v), priceMaxRate)
}

// priceLocalError prints a problem the command found itself and returns ExitError: under --json
// {"error": {"code": "local", "message": ...}} on stdout, otherwise "error: <message>" on stderr.
func priceLocalError(env Env, jsonOut bool, message string) int {
	if jsonOut {
		localWriteJSON(env.Stdout, map[string]any{"error": map[string]string{"code": "local", "message": message}})
		return ExitError
	}
	fmt.Fprintf(env.Stderr, "error: %s\n", message)
	return ExitError
}

// priceModelPath is the admin path of one model object.
func priceModelPath(model string) string { return "/admin/v1/objects/model/" + url.PathEscape(model) }

// priceDecodeModel reads a model object answer: its version and its spec. The spec is decoded
// strictly, so a field this CLI does not know is an error rather than dropped on the write back.
func priceDecodeModel(body []byte) (int64, core.ModelSpec, error) {
	var obj struct {
		Version int64           `json:"version"`
		Spec    json.RawMessage `json:"spec"`
	}
	var spec core.ModelSpec
	if err := json.Unmarshal(body, &obj); err != nil {
		return 0, spec, err
	}
	dec := json.NewDecoder(bytes.NewReader(obj.Spec))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&spec); err != nil {
		return 0, spec, err
	}
	return obj.Version, spec, nil
}

// pricePut writes a model's whole spec back with expected_version, as an audited change.
func pricePut(ctx context.Context, env Env, model string, spec core.ModelSpec, version int64, reason, onBehalfOf string, dryRun bool) (int, []byte, error) {
	body, err := json.Marshal(map[string]any{"spec": spec, "expected_version": version})
	if err != nil {
		return 0, nil, err
	}
	h := map[string]string{core.HeaderReason: reason}
	if onBehalfOf != "" {
		h[core.HeaderOnBehalf] = onBehalfOf
	}
	var q url.Values
	if dryRun {
		q = url.Values{"dry_run": {"true"}}
	}
	return localSend(ctx, env, localRequest{Method: "PUT", Path: priceModelPath(model), Query: q, Header: h, Body: body})
}

// priceWriteAnswer is what a PUT of a model answers with 200: the object and the change, or a no_change error.
type priceWriteAnswer struct {
	Object struct {
		Version int64 `json:"version"`
	} `json:"object"`
	Change struct {
		ID int64 `json:"id"`
	} `json:"change"`
	Error struct {
		Code string `json:"code"`
	} `json:"error"`
}

// priceWriteLine is the human line for one model write.
func priceWriteLine(model string, a priceWriteAnswer, dryRun bool) string {
	switch {
	case a.Error.Code == "no_change":
		return fmt.Sprintf("model %s is unchanged", model)
	case dryRun:
		return fmt.Sprintf("dry run: model %s would be version %d; nothing was written", model, a.Object.Version)
	}
	return fmt.Sprintf("model %s is now version %d (change %d)", model, a.Object.Version, a.Change.ID)
}

func runPriceSet(ctx context.Context, env Env, args []string) int {
	c, _, _ := findLocal([]string{"price", "set"})
	fs := flag.NewFlagSet("bobr price set", flag.ContinueOnError)
	vendor := fs.String("vendor", "", "change this route vendor's price override instead of the model's price")
	lane := fs.String("lane", "", "with --vendor, change only the vendor's entry in this lane: sync, flex or batch (default: every lane's)")
	rates := map[string]*float64{}
	for _, r := range []struct{ name, help string }{
		{"input", "USD per million input tokens"},
		{"cache-read", "USD per million tokens read from the prompt cache"},
		{"cache-write", "USD per million tokens written to the prompt cache, short or default lifetime"},
		{"cache-write-long", "USD per million tokens written to the prompt cache, long lifetime"},
		{"reasoning", "USD per million reasoning tokens (0 bills them as output)"},
		{"output", "USD per million output tokens"},
		{"audio-input", "USD per million audio input tokens"},
		{"image-input", "USD per million image input tokens"},
		{"audio-output", "USD per million audio output tokens"},
		{"image-output", "USD per million image output tokens"},
		{"per-unit", "USD per unit, for work not billed by token"},
	} {
		rates[r.name] = fs.Float64(r.name, 0, r.help)
	}
	unitKind := fs.String("unit-kind", "", "what one unit is: second, character, image, page, request, item or vendor_unit")
	unitName := fs.String("unit-name", "", "what a vendor_unit is called, for people (billable_tokens, credits); never priced")
	var ruleFlags priceRuleFlag
	fs.Var(&ruleFlags, "rule", "a unit price rule: facts that must all match, then USD per unit; repeat for more rules, first match wins")
	sourceURL := fs.String("source-url", "", "where the price was read, an http or https URL")
	asOf := fs.String("as-of", "", "the day the price was read, YYYY-MM-DD")
	included := fs.Bool("included", false, "the operator's plan or allowance pays for these calls: they cost 0, as subscription; takes no rate (use --clear)")
	clearPrice := fs.Bool("clear", false, "start from an empty price; with --vendor and no other price flag, remove the override")
	force := fs.Bool("force", false, "accept a token rate above 1000 USD per million tokens")
	reason := fs.String("reason", "", "why this change is made; it is stored on the change (default: bobr price set <model>)")
	onBehalfOf := fs.String("on-behalf-of", "", catalog.OnBehalfHelp)
	dryRun := fs.Bool("dry-run", false, "check the change and show it, without writing anything")
	jsonOut := fs.Bool("json", false, "print the answer as JSON")
	pos, code, ok := localParse(env, c, fs, args)
	if !ok {
		return code
	}
	if len(pos) != 1 {
		return localUsageError(env, c, fs, "want one model name: bobr price set <model> [flags]")
	}
	model := pos[0]
	if !core.ValidName(model) {
		return localUsageError(env, c, fs, fmt.Sprintf("%q is not a model name", model))
	}
	given := localGiven(fs)
	if given["vendor"] && !core.ValidName(*vendor) {
		return localUsageError(env, c, fs, fmt.Sprintf("--vendor must be a vendor name, got %q", *vendor))
	}
	if given["lane"] {
		switch {
		case !given["vendor"]:
			return localUsageError(env, c, fs, "--lane picks one of a route vendor's entries: give --vendor too")
		case *lane != core.LaneSync && *lane != core.LaneFlex && *lane != core.LaneBatch:
			return localUsageError(env, c, fs, fmt.Sprintf("--lane must be sync, flex or batch, got %q", *lane))
		}
	}
	priceFlags := false
	for _, name := range []string{"input", "cache-read", "cache-write", "cache-write-long", "reasoning", "output",
		"audio-input", "image-input", "audio-output", "image-output", "per-unit", "unit-kind", "unit-name", "rule", "included", "source-url", "as-of"} {
		priceFlags = priceFlags || given[name]
	}
	if !priceFlags && !*clearPrice {
		return localUsageError(env, c, fs, "give a price flag (--input, --output, --rule, --included, ...), --unit-kind, --unit-name, --source-url, --as-of or --clear")
	}
	if len(ruleFlags) > priceMaxRules {
		return localUsageError(env, c, fs, fmt.Sprintf("--rule: at most %d rules", priceMaxRules))
	}
	var rules []core.UnitRule
	for _, v := range ruleFlags {
		r, err := priceParseRule(v)
		if err != nil {
			return localUsageError(env, c, fs, err.Error())
		}
		rules = append(rules, r)
	}
	for _, name := range []string{"input", "cache-read", "cache-write", "cache-write-long", "reasoning", "output",
		"audio-input", "image-input", "audio-output", "image-output", "per-unit"} {
		v := *rates[name]
		if !given[name] {
			continue
		}
		if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			return localUsageError(env, c, fs, fmt.Sprintf("--%s must be a number >= 0, got %s", name, priceNumber(v)))
		}
		if name != "per-unit" && v > priceMaxRate && !*force {
			return localUsageError(env, c, fs, priceTooHigh("--"+name, v))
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

	// apply sets the given fields on base, or on an empty price with --clear.
	apply := func(base core.Price) core.Price {
		if *clearPrice {
			base = core.Price{}
		}
		for name, field := range map[string]*float64{
			"input": &base.Input, "cache-read": &base.CacheRead, "cache-write": &base.CacheWrite, "cache-write-long": &base.CacheWriteLong,
			"reasoning": &base.Reasoning, "output": &base.Output, "audio-input": &base.AudioInput, "image-input": &base.ImageInput,
			"audio-output": &base.AudioOutput, "image-output": &base.ImageOutput, "per-unit": &base.PerUnit,
		} {
			if given[name] {
				*field = *rates[name]
			}
		}
		if given["unit-kind"] {
			base.UnitKind = *unitKind
		}
		if given["unit-name"] {
			base.UnitName = *unitName
		}
		if len(rules) > 0 {
			base.UnitRules = rules // the rules given replace the whole list, in their order
		}
		if given["source-url"] {
			base.SourceURL = *sourceURL
		}
		if given["as-of"] {
			base.AsOf = *asOf
		}
		if given["included"] {
			base.Included = *included
		}
		return base
	}
	if *vendor == "" {
		spec.Price = apply(spec.Price)
	} else {
		found := false
		for i := range spec.Route {
			for j := range spec.Route[i].Vendors {
				rv := &spec.Route[i].Vendors[j]
				if rv.Vendor != *vendor || (*lane != "" && rv.LaneOf() != *lane) {
					continue
				}
				found = true
				if *clearPrice && !priceFlags {
					rv.Price = nil // remove the override: the vendor's calls bill at the model's price
					continue
				}
				base := spec.Price
				if rv.Price != nil {
					base = *rv.Price
				}
				p := apply(base)
				if !priceHasRate(p) {
					return localUsageError(env, c, fs, "a vendor price needs a rate; --clear with --vendor and no other price flag removes the override")
				}
				rv.Price = &p
			}
		}
		if !found && *lane != "" {
			return priceLocalError(env, *jsonOut, fmt.Sprintf("vendor %s has no %s entry in the route of model %s", *vendor, *lane, model))
		}
		if !found {
			return priceLocalError(env, *jsonOut, fmt.Sprintf("vendor %s is not in the route of model %s", *vendor, model))
		}
	}

	why := strings.TrimSpace(*reason)
	if why == "" {
		why = "bobr price set " + model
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
