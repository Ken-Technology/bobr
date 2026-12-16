// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"op", "set"},
		Summary: "Switch an operation's model, vendor order, thinking level, max tokens, temperature, privacy, picks or tenant keys, or mark it sensitive",
		Args: slices.Concat(
			[]Arg{{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "operation name, like support.reply"}},
			settingsArgs,
			[]Arg{
				{Name: "vendors", Kind: ArgList, Help: "the vendor order, one per tier of the model's route, like fake-b,fake-a; " +
					"an empty value or list clears it"},
				{Name: "sensitive", Kind: ArgBool, Help: "true: never store the texts of this operation's calls; false stores them again; " +
					"needs the admin role"},
			},
		),
		Write: true,
		Build: func(v Values) (Request, error) {
			if !slices.ContainsFunc(opSetFlags, v.Has) {
				return Request{}, errors.New("give at least one of " + opSetFlagList)
			}
			// A merge patch: only the settings given change, and the rest of the operation stays. An empty
			// value or 0 is left out of it, so a patch of only those would change nothing. --vendors '' and
			// --thinking '' are a null, which clears the order or the level, and --sensitive=false is a value.
			s, err := settingsFrom(v)
			if err != nil {
				return Request{}, err
			}
			b, err := json.Marshal(s)
			if err != nil {
				return Request{}, err
			}
			settings := map[string]any{}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(b, &fields); err != nil {
				return Request{}, err
			}
			for k, x := range fields {
				settings[k] = x
			}
			if v.Has("thinking") && v.String("thinking") == "" {
				settings["thinking"] = nil // --thinking '' is a null, which clears the level
			}
			if v.Has("vendors") {
				order, err := vendorOrder(v.List("vendors"))
				if err != nil {
					return Request{}, err
				}
				settings["vendors"] = order // nil clears it
			}
			if v.Has("privacy") {
				// tenancy: the flag replaces the requirement whole, so each key is in the patch, an unset one null;
				// --privacy none is a null, which clears it.
				settings["privacy"] = privacyPatch(s.Privacy)
			}
			// cache: exactly the cache flags given, false and 0 written out, so the merge keeps the other keys.
			if cache, err := cachePatch(v); err != nil {
				return Request{}, err
			} else if cache != nil {
				settings["cache"] = cache
			}
			patch := map[string]any{}
			if len(settings) > 0 {
				patch["settings"] = settings
			}
			if v.Has("sensitive") {
				patch["sensitive"] = v.Bool("sensitive")
			}
			if len(patch) == 0 {
				return Request{}, errors.New("give a value for at least one of --model, --thinking, --max-tokens, --temperature, --sensitive, --vendors, " +
					"--cache-response, --cache-ttl, --cache-scope, --cache-sampling, --cache-buckets, --cache-ignore, --cache-plan, --cache-hold, " +
					"--cache-predict: an empty value or 0 changes nothing")
			}
			return Request{Method: "PATCH", Path: objectPath(core.KindOperation, v.String("name")), Body: map[string]any{"patch": patch}}, nil
		},
		Print: printSettingsWrite,
	})
}

// opSetFlags are the flags of op set that change something; opSetFlagList names them for its errors.
var (
	opSetFlags = slices.Concat([]string{"model", "thinking", "max-tokens", "temperature", "sensitive", "vendors", "privacy", "pick",
		"no-picks", "tenant-keys"}, cacheArgs)
	opSetFlagList = "--model, --thinking, --max-tokens, --temperature, --sensitive, --vendors, --privacy, --pick, --no-picks, --tenant-keys, " +
		"--cache-response, --cache-ttl, --cache-scope, --cache-sampling, --cache-buckets, --cache-ignore, --cache-plan, --cache-hold, --cache-predict"
)

// privacyPatch is a merge patch's settings.privacy for n: nil (a null) for none, else every key of the requirement,
// each one n does not set null, so the patch replaces the requirement instead of merging into it.
func privacyPatch(n *core.PrivacyNeed) any {
	if n.Empty() {
		return nil
	}
	orNull := func(set bool) any {
		if set {
			return true
		}
		return nil
	}
	var regions any
	if len(n.Regions) > 0 {
		regions = n.Regions
	}
	return map[string]any{"zdr": orNull(n.ZDR), "no_training": orNull(n.NoTraining), "regions": regions}
}

// vendorOrder reads --vendors: vendor names, comma-separated, in one value or more. No name at all,
// as an empty value gives, is nil, which clears the order.
func vendorOrder(values []string) ([]string, error) {
	var order []string
	for _, value := range values {
		if strings.TrimSpace(value) == "" {
			continue
		}
		for _, name := range strings.Split(value, ",") {
			if name = strings.TrimSpace(name); name == "" {
				return nil, fmt.Errorf("--vendors %q holds an empty vendor name", value)
			}
			order = append(order, name)
		}
	}
	return order, nil
}
