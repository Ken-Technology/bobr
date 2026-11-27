// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// decodes checks that spec decodes as kind and returns the decoded value.
func decodes(t *testing.T, kind Kind, spec string) any {
	t.Helper()
	v, err := DecodeSpec(kind, json.RawMessage(spec))
	if err != nil {
		t.Fatalf("%s %s: %v", kind, spec, err)
	}
	return v
}

// refused checks that spec is refused as kind with an error that holds want, such as the field's path.
func refused(t *testing.T, kind Kind, spec, want string) {
	t.Helper()
	_, err := DecodeSpec(kind, json.RawMessage(spec))
	if err == nil {
		t.Errorf("%s %s: decoded, want an error about %s", kind, spec, want)
	} else if !strings.Contains(err.Error(), want) {
		t.Errorf("%s %s: error %q does not hold %q", kind, spec, err, want)
	}
}

func TestFamilySpecValidation(t *testing.T) {
	got := decodes(t, KindFamily, `{"catalog_family":"acme/swift","current":"swift-2","follow":"latest"}`)
	if want := (&FamilySpec{CatalogFamily: "acme/swift", Current: "swift-2", Follow: "latest"}); *got.(*FamilySpec) != *want {
		t.Errorf("decoded %+v, want %+v", got, want)
	}
	long := "acme/" + strings.Repeat("s", 252) // 257 bytes
	for _, c := range []struct{ spec, want string }{
		{`{"catalog_family":"swift","current":"swift-2"}`, `catalog_family: must be a catalog family as <lab>/<line>, got "swift"`},
		{`{"catalog_family":"Acme/swift","current":"swift-2"}`, `catalog_family: must be a catalog family as <lab>/<line>, got "Acme/swift"`},
		{`{"catalog_family":"` + long + `","current":"swift-2"}`, "catalog_family: must be a catalog family"},
		{`{"catalog_family":"acme/swift","current":"Swift"}`, `current: must be a model name, got "Swift"`},
		{`{"catalog_family":"acme/swift","current":"swift-2","follow":"newest"}`, `follow: must be latest or off, got "newest"`},
		{`{"catalog_family":"acme/swift","current":"swift-2","alias":"x"}`, "alias"},
	} {
		refused(t, KindFamily, c.spec, c.want)
	}
}

func TestCatalogSourceSpecValidation(t *testing.T) {
	decodes(t, KindCatalogSource, `{"kind":"file","location":"demo.yaml"}`)
	got := decodes(t, KindCatalogSource, `{"kind":"openrouter","enabled":true,"every_seconds":3600}`).(*CatalogSourceSpec)
	if got.Kind != "openrouter" || got.Enabled == nil || !*got.Enabled || got.EverySeconds != 3600 {
		t.Errorf("decoded %+v", got)
	}
	const fileText = "location: must be a relative path inside BOBR_CATALOG_DIR, with no .., got "
	for _, c := range []struct{ spec, want string }{
		{`{"kind":"ftp"}`, `kind: must be seed, modelsdev, litellm, openrouter, vercel, file or vendors, got "ftp"`},
		{`{"kind":"file","location":""}`, fileText + `""`},
		{`{"kind":"file"}`, fileText + `""`},
		{`{"kind":"file","location":"/etc/x.yaml"}`, fileText + `"/etc/x.yaml"`},
		{`{"kind":"file","location":"../x.yaml"}`, fileText + `"../x.yaml"`},
		{`{"kind":"file","location":"a/../b.yaml"}`, fileText + `"a/../b.yaml"`},
		{`{"kind":"file","location":"a\\b.yaml"}`, fileText},
		{`{"kind":"file","location":"."}`, fileText + `"."`},
		{`{"kind":"file","location":"a\u0000b.yaml"}`, fileText},
		{`{"kind":"file","location":"a\tb.yaml"}`, fileText},
		{`{"kind":"file","location":"a\u007fb.yaml"}`, fileText},
		{`{"kind":"modelsdev","location":"ftp://x"}`, `location: must be an http or https URL with no user info or fragment, got "ftp://x"`},
		{`{"kind":"modelsdev","location":"https://u:p@example.com/api.json"}`, "location: must be an http or https URL with no user info or fragment"},
		{`{"kind":"vendors","location":"https://example.com/x"}`, "location: must be empty for a vendors source"},
		{`{"kind":"openrouter","every_seconds":30}`, "every_seconds: must be 0 or at least 60, got 30"},
	} {
		refused(t, KindCatalogSource, c.spec, c.want)
	}
}

func TestVendorCatalogValidation(t *testing.T) {
	vendor := func(catalog string) string {
		return `{"adapter":"openai","base_url":"https://api.example.com/v1","catalog":` + catalog + `}`
	}
	got := decodes(t, KindVendor, vendor(`{"provider":"demo-a","prices":"manual","templates":[{"labs":["acme"],"template":"acme-{model}"}],"map":{"Swift-2":"acme/swift-2"}}`)).(*VendorSpec)
	if c := got.Catalog; c == nil || c.Provider != "demo-a" || c.Prices != "manual" || len(c.Templates) != 1 ||
		c.Templates[0].Template != "acme-{model}" || c.Map["Swift-2"] != "acme/swift-2" {
		t.Errorf("decoded catalog %+v", got.Catalog)
	}
	for _, c := range []struct{ catalog, want string }{
		{`{"prices":"free"}`, `catalog.prices: must be catalog or manual, got "free"`},
		{`{"list":"Bad"}`, `catalog.list: must be off or a lister name, got "Bad"`},
		{`{"templates":[{"labs":["acme"],"template":"acme-model"}]}`, `catalog.templates[0].template: must hold {model} once, at most 256 bytes, got "acme-model"`},
		{`{"templates":[{"labs":["acme"],"template":"{model}{model}"}]}`, `catalog.templates[0].template: must hold {model} once`},
		{`{"templates":[{"labs":[],"template":"acme-{model}"}]}`, "catalog.templates[0].labs: must name at least one lab"},
		{`{"templates":[{"template":"acme-{model}"}]}`, "catalog.templates[0].labs: must name at least one lab"},
		{`{"map":{"Swift-2":"swift-2"}}`, `catalog.map: "Swift-2": must map a listed id to an identity as <lab>/<model>`},
		{`{"map":{"swift 2":"acme/swift-2"}}`, `catalog.map: "swift 2": must map a listed id to an identity as <lab>/<model>`},
	} {
		refused(t, KindVendor, vendor(c.catalog), c.want)
	}
}

func TestPriceSourceAndContextWindow(t *testing.T) {
	model := func(price, caps, rvPrice string) string {
		return `{"types":["chat"],"price":` + price + `,"capabilities":` + caps +
			`,"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","price":` + rvPrice + `}]}]}`
	}
	got := decodes(t, KindModel, model(`{"input":1,"source":"carried"}`, `{"context_window":128000}`, `{"source":"catalog"}`)).(*ModelSpec)
	if got.Price.Source != "carried" || got.Capabilities.ContextWindow != 128000 || got.Route[0].Vendors[0].Price.Source != "catalog" {
		t.Errorf("decoded %+v", got)
	}
	refused(t, KindModel, model(`{"source":"guess"}`, `{}`, `{}`), `price.source: must be manual, catalog, listing or carried, got "guess"`)
	refused(t, KindModel, model(`{}`, `{}`, `{"source":"guess"}`), `route[0].vendors[0].price.source: must be manual, catalog, listing or carried, got "guess"`)
	refused(t, KindModel, model(`{}`, `{"context_window":-1}`, `{}`), "capabilities.context_window: must be >= 0")
}

func TestCatalogSettingsValidation(t *testing.T) {
	got := decodes(t, KindSettings, `{"catalog":{"probe":false,"notify":["ops"],"eval_monthly_cap_usd":250}}`).(*SettingsSpec)
	if c := got.Catalog; c.Probe == nil || *c.Probe || len(c.Notify) != 1 || c.Notify[0] != "ops" || c.EvalMonthlyCapUSD != 250 {
		t.Errorf("decoded %+v", got.Catalog)
	}
	many := make([]string, 21)
	for i := range many {
		many[i] = fmt.Sprintf("c%d", i)
	}
	manyJSON, _ := json.Marshal(many)
	for _, c := range []struct{ catalog, want string }{
		{`{"notify":["Ops"]}`, `catalog.notify: "Ops" is not a channel name`},
		{`{"notify":["ops","ops"]}`, "catalog.notify: names ops twice"},
		{`{"notify":` + string(manyJSON) + `}`, "catalog.notify: names more than 20 channels"},
		{`{"eval_monthly_cap_usd":-1}`, "catalog.eval_monthly_cap_usd: must be between 0 and 1000000, got -1"},
	} {
		refused(t, KindSettings, `{"catalog":`+c.catalog+`}`, c.want)
	}
	// Past 20 channels the names are not checked one by one: the cap is the only problem.
	many[20] = "Ops"
	manyJSON, _ = json.Marshal(many)
	if _, err := DecodeSpec(KindSettings, json.RawMessage(`{"catalog":{"notify":`+string(manyJSON)+`}}`)); err == nil ||
		!strings.HasSuffix(err.Error(), "catalog.notify: names more than 20 channels") || strings.Contains(err.Error(), "Ops") {
		t.Errorf("21 channels, one of them not a name: %v, want only the cap", err)
	}
}

func TestNeedsAdminFamily(t *testing.T) {
	const (
		unlocked = `{"catalog_family":"acme/swift","current":"swift-2"}`
		locked   = `{"catalog_family":"acme/swift","current":"swift-2","locked":true}`
	)
	for _, c := range []struct {
		name          string
		kind          Kind
		before, after string
		want          bool
	}{
		{"family unlocked to unlocked", KindFamily, unlocked, `{"catalog_family":"acme/swift","current":"swift-3"}`, false},
		{"family created unlocked", KindFamily, "", unlocked, false},
		{"family unlocked to locked", KindFamily, unlocked, locked, true},
		{"family locked to unlocked", KindFamily, locked, unlocked, true},
		{"family created locked", KindFamily, "null", locked, true},
		{"family deleted while locked", KindFamily, locked, "null", true},
		{"family spec that is not JSON", KindFamily, unlocked, `{"current":`, true},
		{"catalog_source created", KindCatalogSource, "", `{"kind":"file","location":"demo.yaml"}`, true},
		{"model unchanged", KindModel, `{"types":["chat"]}`, `{"types":["chat"]}`, false},
	} {
		var before, after json.RawMessage
		if c.before != "" {
			before = json.RawMessage(c.before)
		}
		if c.after != "" {
			after = json.RawMessage(c.after)
		}
		if got := NeedsAdmin(c.kind, before, after); got != c.want {
			t.Errorf("%s: NeedsAdmin = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestValidIdentity(t *testing.T) {
	for _, s := range []string{"acme/swift-3", "acme/swift-3.5:beta", "acme/Swift_3+x@2", "a/" + strings.Repeat("b", 200)} {
		if !ValidIdentity(s) {
			t.Errorf("ValidIdentity(%q) = false, want true", s)
		}
	}
	for _, s := range []string{"swift-3", "acme/", "/swift", "acme/swift/3", "Acme/swift", "acme/swift 3", "acme/.", "acme/..",
		"acme/.swift", "acme/-swift", "acme/@swift",
		"acme/" + strings.Repeat("b", 201), strings.Repeat("a", 100) + "/" + strings.Repeat("b", 160), ""} {
		if ValidIdentity(s) {
			t.Errorf("ValidIdentity(%q) = true, want false", s)
		}
	}
}
