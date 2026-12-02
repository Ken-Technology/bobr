// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/core"
)

// `bobr price import` sets the prices of many models from one YAML or JSON file:
//
//	prices:
//	  - model: small-1                  # the model's own price; replaces it whole
//	    price: {input: 1, cache_read: 0.1, output: 2, as_of: "2026-11-01"}
//	  - model: small-1
//	    vendor: fake-a                  # the price for calls fake-a serves; replaces the override whole
//	    price: {input: 0.8, output: 1.6}
//	  - model: small-1
//	    vendor: fake-b
//	    price: {}                       # an empty vendor price removes the override
//
// Every entry is checked, and every new model spec validated, before anything is written. Then
// it writes each model whose prices change once, with expected_version. A model whose prices
// already match is not written, so a second run writes nothing.
func init() {
	registerLocal(localCommand{
		path:    []string{"price", "import"},
		usage:   "price import <file> [--force] [--reason R] [--on-behalf-of X] [--dry-run] [--json]",
		summary: "Set the prices of many models from a YAML or JSON file",
		run:     runPriceImport,
	})
}

// priceEntry is one entry of a price file.
type priceEntry struct {
	Model  string      `json:"model"`
	Vendor string      `json:"vendor"`
	Price  *core.Price `json:"price"`
}

// priceModelPlan is one model of a price file: what was read, and the spec after its entries.
type priceModelPlan struct {
	name    string
	first   int // the index of the model's first entry
	version int64
	old     []byte // the spec as read, marshaled
	spec    core.ModelSpec
}

// priceImported is one written model in the --json answer.
type priceImported struct {
	Model    string `json:"model"`
	Version  int64  `json:"version"`
	ChangeID int64  `json:"change_id"`
}

// priceStringFields are the fields of a price file that hold text, whatever YAML makes of it.
var priceStringFields = map[string]bool{"model": true, "vendor": true, "unit_kind": true, "source_url": true, "as_of": true}

// priceAsWritten makes YAML read a price file as a person means it. YAML reads a plain 2026-11-01
// as a timestamp and 123 as a number, so a name or a field that holds text is read as the text
// written, and so is a timestamp anywhere: no field of a price file is a time. A .nan or .inf
// is an error: a price is a finite number.
func priceAsWritten(n *yaml.Node, key string) error {
	switch n.Kind {
	case yaml.DocumentNode, yaml.SequenceNode:
		for _, c := range n.Content {
			if err := priceAsWritten(c, ""); err != nil {
				return err
			}
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			if err := priceAsWritten(n.Content[i+1], n.Content[i].Value); err != nil {
				return err
			}
		}
	case yaml.ScalarNode:
		switch {
		case n.ShortTag() == "!!timestamp" || (priceStringFields[key] && n.ShortTag() != "!!null"):
			n.Tag = "!!str"
		case n.ShortTag() == "!!float":
			var f float64
			if err := n.Decode(&f); err == nil && (math.IsNaN(f) || math.IsInf(f, 0)) {
				return fmt.Errorf("line %d: %s is not a price; prices must be finite numbers", n.Line, n.Value)
			}
		}
	}
	return nil
}

// priceDecodeFile reads a price file's entries. bad[i] is the problem with entry i, or nil; a
// problem with the file as a whole is err.
func priceDecodeFile(raw []byte) (entries []priceEntry, bad []error, err error) {
	var root yaml.Node
	if err := yaml.Unmarshal(raw, &root); err != nil {
		return nil, nil, err
	}
	if err := priceAsWritten(&root, ""); err != nil {
		return nil, nil, err
	}
	var doc any
	if root.Kind != 0 { // an empty file has no document: it gives the problem below
		if err := root.Decode(&doc); err != nil {
			return nil, nil, err
		}
	}
	asJSON, err := json.Marshal(doc)
	if err != nil {
		return nil, nil, fmt.Errorf("the file must be a mapping with prices: %v", err)
	}
	var top struct {
		Prices []json.RawMessage `json:"prices"`
	}
	dec := json.NewDecoder(bytes.NewReader(asJSON))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&top); err != nil || top.Prices == nil {
		return nil, nil, fmt.Errorf("the file must be a mapping with one key, prices, a list of entries")
	}
	entries, bad = make([]priceEntry, len(top.Prices)), make([]error, len(top.Prices))
	for i, e := range top.Prices {
		dec := json.NewDecoder(bytes.NewReader(e))
		dec.DisallowUnknownFields()
		if bad[i] = dec.Decode(&entries[i]); bad[i] != nil {
			entries[i] = priceEntry{}
		}
	}
	return entries, bad, nil
}

func runPriceImport(ctx context.Context, env Env, args []string) int {
	c, _, _ := findLocal([]string{"price", "import"})
	fs := flag.NewFlagSet("bobr price import", flag.ContinueOnError)
	force := fs.Bool("force", false, "accept a token rate above 1000 USD per million tokens")
	reason := fs.String("reason", "", "why this change is made; it is stored on each change (default: bobr price import <file name>)")
	onBehalfOf := fs.String("on-behalf-of", "", catalog.OnBehalfHelp)
	dryRun := fs.Bool("dry-run", false, "check the changes and show them, without writing anything")
	jsonOut := fs.Bool("json", false, "print the answer as JSON")
	pos, code, ok := localParse(env, c, fs, args)
	if !ok {
		return code
	}
	if len(pos) != 1 {
		return localUsageError(env, c, fs, "want one file: bobr price import <file>")
	}
	file := pos[0]
	raw, err := os.ReadFile(file)
	if err != nil {
		return priceLocalError(env, *jsonOut, fmt.Sprintf("cannot read %s: %v", file, err))
	}
	entries, bad, err := priceDecodeFile(raw)
	if err != nil {
		return priceLocalError(env, *jsonOut, fmt.Sprintf("%s: %v", file, err))
	}
	// Problems are numbered by entry, in file order; perEntry holds them until the end.
	perEntry := make([][]string, len(entries))
	addTo := func(i int, format string, a ...any) {
		perEntry[i] = append(perEntry[i], fmt.Sprintf("entry %d: ", i+1)+fmt.Sprintf(format, a...))
	}
	broken := make([]bool, len(entries)) // the entry could not be decoded: that is its one problem
	for i, err := range bad {
		if err != nil {
			addTo(i, "%v", err)
			broken[i] = true
		}
	}

	// The checks that need no server.
	type key struct{ model, vendor string }
	firstOf := map[key]int{}
	for i, e := range entries {
		if broken[i] {
			continue
		}
		if !core.ValidName(e.Model) {
			addTo(i, "model must be a model name, got %q", e.Model)
		}
		if e.Vendor != "" && !core.ValidName(e.Vendor) {
			addTo(i, "vendor must be a vendor name, got %q", e.Vendor)
		}
		if j, ok := firstOf[key{e.Model, e.Vendor}]; ok {
			addTo(i, "same model and vendor as entry %d", j+1)
		} else {
			firstOf[key{e.Model, e.Vendor}] = i
		}
		if e.Price == nil {
			addTo(i, "price is required")
			continue
		}
		negative := false
		for _, r := range priceRates(*e.Price) {
			negative = negative || r.v < 0 || math.IsNaN(r.v)
		}
		if negative {
			addTo(i, "prices must be >= 0")
		}
		for _, r := range priceRates(*e.Price) {
			if r.token && r.v > priceMaxRate && !*force {
				addTo(i, "%s", priceTooHigh(r.field, r.v))
			}
		}
		if e.Vendor != "" && !e.Price.IsZero() && !priceHasRate(*e.Price) {
			addTo(i, "a vendor price needs a rate; price: {} removes the override")
		}
	}

	// Read each model once, in the order it first appears, and check each vendor against its route.
	var plans []*priceModelPlan
	byName := map[string]*priceModelPlan{}
	for i, e := range entries {
		if broken[i] || !core.ValidName(e.Model) || byName[e.Model] != nil {
			continue
		}
		status, body, err := localSend(ctx, env, localRequest{Method: "GET", Path: priceModelPath(e.Model)})
		if err != nil {
			return localUnreachable(env, err)
		}
		if status == 404 {
			addTo(i, "model %s does not exist", e.Model)
			byName[e.Model] = &priceModelPlan{name: e.Model, first: -1}
			continue
		}
		if status >= 400 {
			return localFail(env, *jsonOut, status, body)
		}
		version, spec, err := priceDecodeModel(body)
		if err != nil {
			return priceLocalError(env, *jsonOut, fmt.Sprintf("cannot read model %s: %v", e.Model, err))
		}
		old, _ := json.Marshal(spec)
		p := &priceModelPlan{name: e.Model, first: i, version: version, old: old, spec: spec}
		plans = append(plans, p)
		byName[e.Model] = p
	}
	for i, e := range entries {
		p := byName[e.Model]
		if broken[i] || e.Vendor == "" || p == nil || p.first < 0 {
			continue
		}
		inRoute := false
		for _, tier := range p.spec.Route {
			for _, rv := range tier.Vendors {
				inRoute = inRoute || rv.Vendor == e.Vendor
			}
		}
		if !inRoute {
			addTo(i, "vendor %s is not in the route of model %s", e.Vendor, e.Model)
		}
	}

	// Apply each model's entries and validate the new spec, for models whose entries are all good.
	var modelProblems []string
	for _, p := range plans {
		good := true
		for i, e := range entries {
			if e.Model == p.name && (broken[i] || len(perEntry[i]) > 0) {
				good = false
			}
		}
		if !good {
			continue
		}
		for _, e := range entries {
			if e.Model != p.name {
				continue
			}
			if e.Vendor == "" {
				p.spec.Price = *e.Price
				continue
			}
			for ti := range p.spec.Route {
				for vi := range p.spec.Route[ti].Vendors {
					rv := &p.spec.Route[ti].Vendors[vi]
					if rv.Vendor != e.Vendor {
						continue
					}
					if e.Price.IsZero() {
						rv.Price = nil
					} else {
						price := *e.Price
						rv.Price = &price
					}
				}
			}
		}
		newSpec, err := json.Marshal(p.spec)
		if err == nil {
			_, err = core.DecodeSpec(core.KindModel, newSpec)
		}
		if err != nil {
			modelProblems = append(modelProblems, fmt.Sprintf("model %s: %v", p.name, err))
		}
	}

	var all []string
	for _, ps := range perEntry {
		all = append(all, ps...)
	}
	all = append(all, modelProblems...)
	if len(all) > 0 {
		if *jsonOut {
			localWriteJSON(env.Stdout, map[string]any{
				"error":    map[string]string{"code": "local", "message": fmt.Sprintf("%s: %d problems", file, len(all))},
				"problems": all,
			})
			return ExitError
		}
		for _, p := range all {
			fmt.Fprintf(env.Stderr, "error: %s: %s\n", file, p)
		}
		return ExitError
	}

	// Write each model whose prices change.
	why := strings.TrimSpace(*reason)
	if why == "" {
		why = "bobr price import " + filepath.Base(file)
	}
	toWrite := 0
	for _, p := range plans {
		if now, _ := json.Marshal(p.spec); !bytes.Equal(now, p.old) {
			toWrite++
		}
	}
	changed, unchanged := []priceImported{}, []string{}
	var lines []string
	for _, p := range plans {
		if now, _ := json.Marshal(p.spec); bytes.Equal(now, p.old) {
			unchanged = append(unchanged, p.name)
			lines = append(lines, fmt.Sprintf("model %s is unchanged", p.name))
			continue
		}
		status, body, err := pricePut(ctx, env, p.name, p.spec, p.version, why, strings.TrimSpace(*onBehalfOf), *dryRun)
		if err == nil && status < 400 {
			var a priceWriteAnswer
			if err = json.Unmarshal(body, &a); err == nil {
				if a.Error.Code == "no_change" {
					unchanged = append(unchanged, p.name)
				} else {
					changed = append(changed, priceImported{Model: p.name, Version: a.Object.Version, ChangeID: a.Change.ID})
				}
				lines = append(lines, priceWriteLine(p.name, a, *dryRun))
				continue
			}
		}
		// The import stops at the first failed write; the lines so far say what was written.
		if !*jsonOut {
			for _, l := range lines {
				fmt.Fprintln(env.Stdout, l)
			}
		}
		if err != nil {
			code = localUnreachable(env, err)
		} else {
			code = localFail(env, *jsonOut, status, body)
		}
		// A usage error, like a reason with a line break, fails every write the same way: running again does not help.
		if !*jsonOut && !errors.As(err, new(usageErr)) {
			written := len(changed)
			if *dryRun {
				written = 0
			}
			fmt.Fprintf(env.Stderr, "%d of %d models were written before the error; running the import again finishes it: written models come back unchanged\n",
				written, toWrite)
		}
		return code
	}
	if *jsonOut {
		localWriteJSON(env.Stdout, map[string]any{"changed": changed, "unchanged": unchanged, "dry_run": *dryRun})
		return ExitOK
	}
	for _, l := range lines {
		fmt.Fprintln(env.Stdout, l)
	}
	fmt.Fprintf(env.Stdout, "%d changed, %d unchanged\n", len(changed), len(unchanged))
	return ExitOK
}
