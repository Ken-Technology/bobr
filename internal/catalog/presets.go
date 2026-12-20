// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/Ken-Technology/bobr/internal/adapter/presets"
	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"vendor", "presets"},
		Summary: "List the vendor presets: where a vendor's API is and how bobr talks to it",
		Build: func(Values) (Request, error) {
			return Request{Method: "GET", Path: "/admin/v1/presets"}, nil
		},
		Print: printPresets,
	})
}

// printPresets prints GET /admin/v1/presets as a table: NAME, ADAPTER, BASE URL and TYPES, the types joined by
// ",". An empty base URL, which the user gives, shows (--base-url).
func printPresets(w io.Writer, body []byte) error {
	var ps []presets.Preset
	if err := json.Unmarshal(body, &ps); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tADAPTER\tBASE URL\tTYPES")
	for _, p := range ps {
		types := make([]string, len(p.Types))
		for i, t := range p.Types {
			types[i] = string(t)
		}
		baseURL := p.BaseURL
		if baseURL == "" {
			baseURL = "(--base-url)"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", p.Name, p.Adapter, baseURL, strings.Join(types, ","))
	}
	return tw.Flush()
}

// presetSpec is vendor add's spec: the preset's fields when --preset is given, then every flag given. It reads
// the presets embedded in the binary, so the CLI and the MCP tool fill the same spec, and it calls no vendor.
func presetSpec(v Values) (core.VendorSpec, error) {
	var spec core.VendorSpec
	name := v.String("preset")
	var p presets.Preset
	if name != "" {
		var ok bool
		if p, ok = presets.Find(name); !ok {
			return spec, fmt.Errorf("unknown preset %q; the presets are: %s", name, strings.Join(presets.Names(), ", "))
		}
		spec = core.VendorSpec{Adapter: p.Adapter, BaseURL: p.BaseURL, Auth: p.Auth, KeyHeader: p.KeyHeader,
			Platform: p.Platform, Dialect: p.Dialect, Query: p.Query}
	} else {
		for _, f := range []string{"adapter", "base-url"} {
			if !v.Has(f) {
				return spec, fmt.Errorf("--%s is required", f) // the catalog's own words for a missing flag
			}
		}
	}
	spec, err := vendorFlags(spec, v)
	if err != nil {
		return spec, err
	}
	if name != "" {
		if strings.Contains(spec.BaseURL, "{region}") {
			if spec.Region == "" {
				return spec, fmt.Errorf("preset %s needs --region: its base URL is %s", name, spec.BaseURL)
			}
			spec.BaseURL = strings.ReplaceAll(spec.BaseURL, "{region}", spec.Region)
		}
		if spec.BaseURL == "" {
			return spec, fmt.Errorf("preset %s has no base URL: pass --base-url (see %s)", name, p.DocsURL)
		}
	}
	spec.KeyRef = v.String("name")
	return spec, nil
}

// vendorFlags is spec with vendor add's flags over it. A flag given with a value replaces its field; --header,
// --query and --dialect merge key by key over the spec's own. The server checks the values.
func vendorFlags(spec core.VendorSpec, v Values) (core.VendorSpec, error) {
	for _, f := range []struct {
		flag  string
		field *string
	}{
		{"adapter", &spec.Adapter}, {"base-url", &spec.BaseURL}, {"key-header", &spec.KeyHeader},
		{"max-tokens-field", &spec.MaxTokensField}, {"auth", &spec.Auth}, {"platform", &spec.Platform},
		{"region", &spec.Region}, {"service", &spec.Service}, {"project", &spec.Project},
	} {
		if s := v.String(f.flag); s != "" {
			*f.field = s
		}
	}
	for _, h := range v.List("header") {
		k, val, ok := strings.Cut(h, "=")
		if !ok || k == "" {
			return spec, fmt.Errorf("--header %q: want Name=Value", h)
		}
		if spec.Headers == nil {
			spec.Headers = map[string]string{}
		}
		spec.Headers[k] = val
	}
	for _, q := range v.List("query") {
		k, val, ok := strings.Cut(q, "=")
		if !ok || k == "" {
			return spec, fmt.Errorf("--query %q: want name=value", q)
		}
		if spec.Query == nil {
			spec.Query = map[string]string{}
		}
		spec.Query[k] = val
	}
	for _, d := range v.List("dialect") {
		if spec.Dialect == nil {
			spec.Dialect = &core.Dialect{}
		}
		k, val, ok := strings.Cut(d, "=")
		if !ok {
			k = "" // a key with no = is refused
		}
		switch k {
		case "thinking":
			spec.Dialect.Thinking = val
		case "stream_usage":
			spec.Dialect.StreamUsage = val
		case "cost_field":
			spec.Dialect.CostField = val
		case "image_options":
			spec.Dialect.ImageOptions = val
		case "image_api":
			spec.Dialect.ImageAPI = val
		case "image_inputs":
			spec.Dialect.ImageInputs = val
		default:
			return spec, fmt.Errorf("--dialect %q: want thinking=, stream_usage=, cost_field=, image_options=, image_api= or image_inputs=", d)
		}
	}
	return spec, nil
}
