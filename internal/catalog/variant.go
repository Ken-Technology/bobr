// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"slices"
	"strconv"
	"text/tabwriter"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The variant commands: add, change, remove and list the variants of one operation. The writes go through the
// server's variant routes, which check the operation's version, the admin rule and running experiments; list
// reads the operation's object.

func init() {
	op := Arg{Name: "op", Kind: ArgString, Positional: true, Required: true, Help: "operation name, like support.reply"}
	name := Arg{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "variant name, like concise"}
	prompt := Arg{Name: "prompt", Kind: ArgString,
		Help: "the stored prompt the variant runs: name (its production label), name@label, or name@vN to pin version N"}
	const weightHelp = "the variant's weight; its share of calls is its weight over the sum of the weights"

	register(Command{
		Path:    []string{"variant", "add"},
		Summary: "Add a variant to an operation, at weight 0 unless --weight is given",
		Args: slices.Concat([]Arg{op, name, {Name: "weight", Kind: ArgInt, Default: "0", Help: weightHelp}},
			settingsArgs, []Arg{prompt}),
		Write: true,
		Build: func(v Values) (Request, error) {
			s, err := variantSettings(v)
			if err != nil {
				return Request{}, err
			}
			body := map[string]any{"name": v.String("name"), "weight": v.Int("weight")}
			if b, err := json.Marshal(s); err != nil || string(b) != "{}" {
				body["settings"] = s
			}
			return Request{Method: "POST", Path: variantsPath(v.String("op")), Body: body}, nil
		},
		Print: printABWrite,
	})

	register(Command{
		Path:    []string{"variant", "set"},
		Summary: "Change one variant of an operation: its weight or its settings; settings not given stay",
		Args:    slices.Concat([]Arg{op, name, {Name: "weight", Kind: ArgInt, Help: weightHelp}}, settingsArgs, []Arg{prompt}),
		Write:   true,
		Build: func(v Values) (Request, error) {
			body := map[string]any{}
			if v.Has("weight") {
				body["weight"] = v.Int("weight") // a map entry, so a given 0 is sent
			}
			settings, err := variantSettingsPatch(v)
			if err != nil {
				return Request{}, err
			}
			if len(settings) > 0 {
				body["settings"] = settings
			}
			if len(body) == 0 {
				return Request{}, errors.New("give --weight or a setting to change: " + variantSettingFlags +
					"; an empty setting or 0 changes nothing")
			}
			return Request{Method: "PATCH", Path: variantPath(v.String("op"), v.String("name")), Body: body}, nil
		},
		Print: printABWrite,
	})

	register(Command{
		Path:    []string{"variant", "rm"},
		Summary: "Remove a variant from an operation; refused for the control or a weighted arm of a running experiment",
		Args:    []Arg{op, name},
		Write:   true,
		Build: func(v Values) (Request, error) {
			return Request{Method: "DELETE", Path: variantPath(v.String("op"), v.String("name"))}, nil
		},
		Print: printABWrite,
	})

	register(Command{
		Path:    []string{"variant", "list"},
		Summary: "List an operation's variants with their weights, the share of calls each draws now, and their models",
		Args:    []Arg{op},
		Build: func(v Values) (Request, error) {
			return getObject(core.KindOperation, v.String("op")), nil
		},
		Print: printVariants,
		ToolAnswer: func(body []byte) ([]byte, error) {
			rows, err := variantRows(body)
			return toolList("variants", rows, err)
		},
	})
}

// variantSettingFlags names the settings flags of variant set for its error.
const variantSettingFlags = "--model, --thinking, --max-tokens, --temperature, --prompt, --privacy, --pick, --no-picks, --tenant-keys, " +
	"--cache-response, --cache-ttl, --cache-scope, --cache-sampling, --cache-buckets, --cache-ignore, --cache-plan, --cache-hold, --cache-predict"

// variantsPath is the route that adds a variant to operation op; variantPath is the route of its variant name.
func variantsPath(op string) string {
	return "/admin/v1/operations/" + url.PathEscape(op) + "/variants"
}

func variantPath(op, name string) string { return variantsPath(op) + "/" + url.PathEscape(name) }

// variantSettings reads settingsArgs and --prompt into core.Settings, setting only the fields given.
func variantSettings(v Values) (core.Settings, error) {
	s, err := settingsFrom(v)
	if err != nil {
		return core.Settings{}, err
	}
	if v.Has("prompt") {
		ref, err := parsePromptRef(v.String("prompt"))
		if err != nil {
			return core.Settings{}, fmt.Errorf("--prompt: %w", err)
		}
		s.Prompt = ref
	}
	return s, nil
}

// variantSettingsPatch is the settings the flags give, as a merge patch on the variant's settings: only the fields
// given. --prompt and --privacy each replace the stored value whole, so every key of theirs is in the patch, an
// unset one null. An empty --thinking is a null, which clears the variant's level.
func variantSettingsPatch(v Values) (map[string]any, error) {
	s, err := variantSettings(v)
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(b, &fields); err != nil {
		return nil, err
	}
	patch := map[string]any{}
	for k, x := range fields {
		patch[k] = x
	}
	if v.Has("thinking") && v.String("thinking") == "" {
		patch["thinking"] = nil // --thinking '' clears the variant's own level
	}
	if p := s.Prompt; p != nil {
		ref := map[string]any{"name": p.Name, "label": nil, "version": nil}
		if p.Label != "" {
			ref["label"] = p.Label
		}
		if p.Version != 0 {
			ref["version"] = p.Version
		}
		patch["prompt"] = ref
	}
	if v.Has("privacy") {
		patch["privacy"] = privacyPatch(s.Privacy)
	}
	// cache: exactly the cache flags given, false and 0 written out, as op set sends them.
	cache, err := cachePatch(v)
	if err != nil {
		return nil, err
	}
	if cache != nil {
		patch["cache"] = cache
	}
	return patch, nil
}

// variantRow is one variant as bobr variant list prints it and the variant_list tool answers it.
type variantRow struct {
	Name     string        `json:"name"`
	Weight   int           `json:"weight"`
	Share    float64       `json:"share"`             // the share of calls it draws now, from 0 to 1, to three places
	Model    string        `json:"model,omitempty"`   // its own model, else the operation's
	Settings core.Settings `json:"settings,omitzero"` // its own settings, over the operation's
}

// variantRows reads an operation object's variants. The share is the variant's weight over the sum of the weights.
// An operation with no variants runs default at 100.
func variantRows(body []byte) ([]variantRow, error) {
	var o core.Object
	if err := json.Unmarshal(body, &o); err != nil {
		return nil, err
	}
	var spec core.OperationSpec
	if len(o.Spec) > 0 {
		if err := json.Unmarshal(o.Spec, &spec); err != nil {
			return nil, err
		}
	}
	vs := spec.Variants
	if len(vs) == 0 {
		vs = []core.Variant{{Name: core.DefaultVariant, Weight: 100}}
	}
	sum := 0
	for _, v := range vs {
		sum += v.Weight
	}
	rows := make([]variantRow, 0, len(vs))
	for _, v := range vs {
		r := variantRow{Name: v.Name, Weight: v.Weight, Model: cmp.Or(v.Settings.Model, spec.Settings.Model), Settings: v.Settings}
		if sum > 0 {
			r.Share = math.Round(float64(v.Weight)*1000/float64(sum)) / 1000
		}
		rows = append(rows, r)
	}
	return rows, nil
}

// printVariants prints an operation object's variants, one line each under NAME WEIGHT SHARE MODEL. The share is a
// percentage, to one decimal place. The model is the variant's own, else the operation's, else "-".
func printVariants(w io.Writer, body []byte) error {
	rows, err := variantRows(body)
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tWEIGHT\tSHARE\tMODEL")
	for _, r := range rows {
		share := math.Round(r.Share*1000) / 10
		fmt.Fprintf(tw, "%s\t%d\t%s%%\t%s\n", r.Name, r.Weight, strconv.FormatFloat(share, 'f', -1, 64), cmp.Or(r.Model, "-"))
	}
	return tw.Flush()
}
