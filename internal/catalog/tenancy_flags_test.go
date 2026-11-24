// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestSettingsFlags(t *testing.T) {
	add := mustFind(t, "op", "add")
	req, err := add.Prepare(Values{"name": "x", "group": "support", "model": "m", "privacy": "zdr,region=eu",
		"pick": []string{"alt-1", "own-1=own-key"}, "tenant-keys": "required"})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(req.Body)
	want := `{"expected_version":0,"spec":{"group":"support","type":"chat","settings":{"model":"m","privacy":{"zdr":true,"regions":["eu"]},` +
		`"picks":{"models":[{"model":"alt-1"},{"model":"own-1","own_key":true}]},"tenant_keys":"required"}}}`
	if string(body) != want {
		t.Fatalf("op add body:\n got %s\nwant %s", body, want)
	}

	// --privacy none builds none; --no-picks an empty allow-list. The same flags go on group add and override add.
	for _, c := range []struct {
		words []string
		v     Values
		want  string
	}{
		{[]string{"op", "add"}, Values{"name": "x", "group": "g", "model": "m", "privacy": "none"},
			`{"expected_version":0,"spec":{"group":"g","type":"chat","settings":{"model":"m"}}}`},
		{[]string{"op", "add"}, Values{"name": "x", "group": "g", "no-picks": true},
			`{"expected_version":0,"spec":{"group":"g","type":"chat","settings":{"picks":{"models":[]}}}}`},
		{[]string{"group", "add"}, Values{"name": "g", "privacy": "no-training", "tenant-keys": "off"},
			`{"expected_version":0,"spec":{"settings":{"privacy":{"no_training":true},"tenant_keys":"off"}}}`},
		{[]string{"override", "add"}, Values{"name": "o", "tenant": "t-eu", "group": "support", "privacy": "region=eu"},
			`{"expected_version":0,"spec":{"tenant":"t-eu","group":"support","settings":{"privacy":{"regions":["eu"]}}}}`},
		{[]string{"override", "add"}, Values{"name": "o", "tenant": "t1", "op": "support.reply", "pick": []any{"alt-1"}},
			`{"expected_version":0,"spec":{"tenant":"t1","operation":"support.reply","settings":{"picks":{"models":[{"model":"alt-1"}]}}}}`},
	} {
		req, err := mustFind(t, c.words...).Prepare(c.v)
		if err != nil {
			t.Errorf("%s %v: %v", c.words, c.v, err)
			continue
		}
		if body, _ := json.Marshal(req.Body); string(body) != c.want {
			t.Errorf("%s %v body:\n got %s\nwant %s", c.words, c.v, body, c.want)
		}
	}

	// Bad values are errors before any request.
	for _, c := range []struct {
		v    Values
		want string
	}{
		{Values{"privacy": "bogus"}, `--privacy: unknown item "bogus"`},
		{Values{"privacy": "zdr,"}, "--privacy: an empty item"},
		{Values{"privacy": ""}, "--privacy needs items"},
		{Values{"pick": []string{"a=b"}}, `--pick "a=b": only own-key may follow =`},
		{Values{"pick": []string{"=own-key"}}, "names no model"},
		{Values{"pick": []string{"alt-1"}, "no-picks": true}, "--pick and --no-picks do not go together"},
	} {
		for _, words := range [][]string{{"op", "add"}, {"group", "add"}, {"override", "add"}, {"op", "set"}} {
			v := Values{"name": "x", "group": "g", "reason": "r"}
			for k, x := range c.v {
				v[k] = x
			}
			if _, err := mustFind(t, words...).Prepare(v); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("%s %v: %v, want an error with %q", words, c.v, err, c.want)
			}
		}
	}
}

func TestOpSetTenancyFlags(t *testing.T) {
	set := mustFind(t, "op", "set")
	for _, c := range []struct {
		v    Values
		want string
	}{
		{Values{"privacy": "zdr"}, `{"patch":{"settings":{"privacy":{"no_training":null,"regions":null,"zdr":true}}}}`},
		{Values{"privacy": "region=eu, no-training"}, `{"patch":{"settings":{"privacy":{"no_training":true,"regions":["eu"],"zdr":null}}}}`},
		{Values{"privacy": "none"}, `{"patch":{"settings":{"privacy":null}}}`},
		{Values{"no-picks": true}, `{"patch":{"settings":{"picks":{"models":[]}}}}`},
		{Values{"pick": []string{"alt-1", "own-1=own-key"}}, `{"patch":{"settings":{"picks":{"models":[{"model":"alt-1"},{"model":"own-1","own_key":true}]}}}}`},
		{Values{"tenant-keys": "use"}, `{"patch":{"settings":{"tenant_keys":"use"}}}`},
		{Values{"privacy": "zdr", "model": "small-1"}, `{"patch":{"settings":{"model":"small-1","privacy":{"no_training":null,"regions":null,"zdr":true}}}}`},
	} {
		c.v["name"], c.v["reason"] = "x", "r"
		req, err := set.Prepare(c.v)
		if err != nil {
			t.Errorf("op set %v: %v", c.v, err)
			continue
		}
		if body, _ := json.Marshal(req.Body); string(body) != c.want {
			t.Errorf("op set %v body:\n got %s\nwant %s", c.v, body, c.want)
		}
	}
	// The first check names the new flags too.
	if _, err := set.Build(Values{"name": "x"}); err == nil || !strings.Contains(err.Error(), "--privacy, --pick, --no-picks, --tenant-keys") {
		t.Errorf("op set with nothing: %v", err)
	}
	// --no-picks=false alone changes nothing.
	if _, err := set.Build(Values{"name": "x", "no-picks": false}); err == nil || !strings.HasPrefix(err.Error(), "give a value for at least one of") {
		t.Errorf("op set --no-picks=false: %v", err)
	}
}

func TestResolveTenancyFlags(t *testing.T) {
	resolve := mustFind(t, "resolve")
	req, err := resolve.Build(Values{"op": "x", "privacy": "zdr", "pick": "alt-1", "explain": true})
	if err != nil {
		t.Fatal(err)
	}
	if got := req.Query.Encode(); got != "operation=x&pick=alt-1&privacy=zdr" {
		t.Errorf("query = %s", got)
	}
	if _, err := resolve.Build(Values{"op": "x", "privacy": "zdr, bogus"}); err == nil || !strings.Contains(err.Error(), `--privacy: unknown item "bogus"`) {
		t.Errorf("a bad --privacy: %v", err)
	}

	body := `{"operation":"support.mixed","group":"support","variant":"default","model_name":"mixed-1","model_version":1,` +
		`"config_hash":"abc","settings":{},"model":{"route":[{"vendors":[{"vendor":"fake-r","vendor_model":"r","send":{"body":{"zdr":true}}}]}]},` +
		`"privacy":{"zdr":true},"dropped":[{"vendor":"fake-a","reason":"zdr: not declared"},{"vendor":"fake-k","credential":"tk_1","reason":"zdr: not declared"}]}`
	var out bytes.Buffer
	if err := printResolved(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"vendors fake-r (request fields)\n", "dropped fake-a: zdr: not declared\n", "dropped fake-k (key tk_1): zdr: not declared\n"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("printResolved has no %q:\n%s", want, out.String())
		}
	}
	if !strings.HasSuffix(out.String(), "vendors fake-r (request fields)\ndropped fake-a: zdr: not declared\ndropped fake-k (key tk_1): zdr: not declared\n") {
		t.Errorf("the dropped lines do not follow the route line:\n%s", out.String())
	}
}
