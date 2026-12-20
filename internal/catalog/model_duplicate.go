// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"fmt"
	"net/url"
	"strings"
)

func init() {
	register(Command{
		Path:    []string{"model", "duplicate"},
		Summary: "Add a model copied from another: the same route, limits, prices and capabilities under a new name",
		Write:   true,
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "the model to copy, like small-1"},
			{Name: "to", Kind: ArgString, Required: true, Help: "the new model's name, like large-1"},
			{Name: "catalog", Kind: ArgString, Help: "the new model's catalog identity, <lab>/<model>, like acme/large-1"},
			{Name: "vendor-model", Kind: ArgList, Help: "vendor=id: the new model's id at that vendor; repeat for each vendor. " +
				"An entry whose id was the old model's name gets the new name"},
		},
		Build: func(v Values) (Request, error) {
			body := map[string]any{"to": v.String("to")}
			if c := v.String("catalog"); c != "" {
				body["catalog"] = c
			}
			ids := map[string]string{}
			for _, pair := range v.List("vendor-model") {
				vendor, id, ok := strings.Cut(pair, "=")
				if vendor, id = strings.TrimSpace(vendor), strings.TrimSpace(id); !ok || vendor == "" || id == "" {
					return Request{}, fmt.Errorf("--vendor-model %q: want vendor=id", pair)
				}
				ids[vendor] = id
			}
			if len(ids) > 0 {
				body["vendor_models"] = ids
			}
			return Request{Method: "POST", Path: "/admin/v1/models/" + url.PathEscape(v.String("name")) + "/duplicate", Body: body}, nil
		},
		Print: printWrite,
	})
}
