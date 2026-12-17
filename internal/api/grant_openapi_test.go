// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Every grant item of the OpenAPI file caps its length at core.MaxGrantLen, so a client that validates against the
// schema refuses an entry the server refuses for its length. The longest grant of each kind the server takes passes
// the schema, and a prompts grant one byte longer, which the pattern alone lets through, does not.
func TestGrantSchemaMaxLength(t *testing.T) {
	doc, err := openapi3.NewLoader().LoadFromFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	name := strings.Repeat("a", 128) + "/" + strings.Repeat("b", 127) // a prompt name of core.MaxPromptNameLen
	valid := []string{core.GrantTenantKeys, core.GrantTenantData, core.BudgetLimitsGrant(strings.Repeat("a", 128)),
		core.RateLimitsGrant(strings.Repeat("a", 128)), core.PromptsGrant(name + "/")}
	tooLong := core.PromptsGrant(name + "b/")
	for _, schema := range []string{"APIKey", "Principal", "CreateKeyRequest"} {
		ref := doc.Components.Schemas[schema]
		if ref == nil || ref.Value.Properties["grants"] == nil {
			t.Fatalf("schema %s has no grants", schema)
		}
		item := ref.Value.Properties["grants"].Value.Items.Value
		if item.MaxLength == nil || *item.MaxLength != uint64(core.MaxGrantLen) {
			t.Errorf("%s grants: maxLength %v, want %d", schema, item.MaxLength, core.MaxGrantLen)
		}
		for _, g := range valid {
			if !core.ValidGrant(g) {
				t.Fatalf("the server refuses %q", g)
			}
			if err := item.VisitJSON(g); err != nil {
				t.Errorf("%s grants refuse the valid grant of %d bytes %.30q...: %v", schema, len(g), g, err)
			}
		}
		if core.ValidGrant(tooLong) || item.VisitJSON(tooLong) == nil {
			t.Errorf("%s grants: a prompts grant of %d bytes passes", schema, len(tooLong))
		}
	}
}
