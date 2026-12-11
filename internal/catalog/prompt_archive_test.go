// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"strings"
	"testing"
)

// --archived sends prompt list and prompt history to the archive's routes; the archive's flags without it, and the
// registry's with it, are usage errors.
func TestPromptArchiveBuild(t *testing.T) {
	prepare := func(words []string, v Values) (Request, error) {
		t.Helper()
		c, _, ok := Find(words)
		if !ok {
			t.Fatalf("%v: not found", words)
		}
		return c.Prepare(v)
	}
	for _, c := range []struct {
		words      []string
		v          Values
		path, want string
	}{
		{[]string{"prompt", "list"}, Values{"archived": true}, "/admin/v1/prompts/archive", ""},
		{[]string{"prompt", "list"}, Values{"archived": true, "tenant": "", "prefix": "support/", "limit": 10, "cursor": "c1"},
			"/admin/v1/prompts/archive", "cursor=c1&limit=10&prefix=support%2F&tenant="},
		{[]string{"prompt", "list"}, Values{"prefix": "support/"}, "/admin/v1/prompts", "prefix=support%2F"},
		{[]string{"prompt", "history"}, Values{"name": "support/reply-system", "archived": true},
			"/admin/v1/prompts/archive/support%2Freply-system/versions", ""},
		{[]string{"prompt", "history"}, Values{"name": "support/reply-system", "archived": true, "tenant": "acme", "after": 3, "limit": 2},
			"/admin/v1/prompts/archive/support%2Freply-system/versions", "after=3&limit=2&tenant=acme"},
		{[]string{"prompt", "history"}, Values{"name": "support/reply-system", "limit": 2},
			"/admin/v1/prompts/support%2Freply-system/versions", "limit=2"},
	} {
		req, err := prepare(c.words, c.v)
		if err != nil || req.Method != "GET" || req.Path != c.path || req.Query.Encode() != c.want {
			t.Errorf("%v %v: %+v, %v; want %s?%s", c.words, c.v, req, err, c.path, c.want)
		}
	}
	for _, c := range []struct {
		words []string
		v     Values
		want  string
	}{
		{[]string{"prompt", "list"}, Values{"cursor": "c1"}, "--tenant, --limit and --cursor need --archived"},
		{[]string{"prompt", "list"}, Values{"archived": true, "tag": "x"}, "--label and --tag filter the registry, not the archive"},
		{[]string{"prompt", "history"}, Values{"name": "a", "after": 1}, "--tenant and --after need --archived"},
		{[]string{"prompt", "history"}, Values{"name": "a", "archived": true, "before": 3}, "--before pages the registry's history"},
	} {
		if _, err := prepare(c.words, c.v); err == nil || !strings.HasPrefix(err.Error(), c.want) {
			t.Errorf("%v %v: %v, want %q", c.words, c.v, err, c.want)
		}
	}
}

func TestPromptArchivePrint(t *testing.T) {
	list, _, _ := Find([]string{"prompt", "list"})
	history, _, _ := Find([]string{"prompt", "history"})
	archived := Values{"archived": true}
	for _, c := range []struct {
		name string
		c    Command
		v    Values
		body string
		want string
	}{
		{"list", list, archived,
			`{"prompts":[{"tenant":"","name":"support/a","versions":2,"oldest_at":"2024-01-02T00:00:00Z","newest_at":"2024-03-01T23:00:00-02:00",` +
				`"source":"git","read_only":true},{"tenant":"acme","name":"support/a","versions":1,"oldest_at":"2024-01-01T00:00:00Z",` +
				`"newest_at":"2024-01-01T00:00:00Z","source":"","read_only":true}],"total":3,"tenants":2,"next_cursor":"WyIiLCJ4Il0"}`,
			"TENANT  NAME       VERSIONS  OLDEST      NEWEST      SOURCE\n" +
				"-       support/a  2         2024-01-02  2024-03-02  git\n" +
				"acme    support/a  1         2024-01-01  2024-01-01  -\n" +
				"3 archived prompts in 2 tenants, read only\n" +
				"more: --cursor WyIiLCJ4Il0\n"},
		{"list one", list, archived,
			`{"prompts":[{"tenant":"","name":"a","versions":1,"oldest_at":"2024-01-01T00:00:00Z","newest_at":"2024-01-01T00:00:00Z",` +
				`"source":"git","read_only":true}],"total":1,"tenants":1}`,
			"TENANT  NAME  VERSIONS  OLDEST      NEWEST      SOURCE\n" +
				"-       a     1         2024-01-01  2024-01-01  git\n" +
				"1 archived prompt in 1 tenant, read only\n"},
		{"list empty", list, archived, `{"prompts":[],"total":0,"tenants":0}`, "no archived prompts\n"},
		{"registry with archive", list, Values{}, `{"prompts":[],"archived":{"prompts":1,"tenants":1}}`,
			"no prompts\nand 1 archived prompt in 1 tenant: bobr prompt list --archived\n"},
		{"registry, empty archive", list, Values{}, `{"prompts":[],"archived":{"prompts":0,"tenants":0}}`, "no prompts\n"},
		{"history", history, archived,
			`{"tenant":"","name":"a","versions":[{"version":1,"spec":{"type":"text","text":"x"},"source":"git",` +
				`"origin_at":"2024-01-01T10:30:59Z","origin_by":"ana","meta":{},"external_id":"g-1","imported_at":"2026-01-01T00:00:00Z",` +
				`"imported_by":"admin"},{"version":2,"spec":{"type":"text","text":"y"},"source":"","origin_at":"2024-01-02T00:00:00Z",` +
				`"origin_by":"","meta":{},"external_id":"g-2","imported_at":"2026-01-01T00:00:00Z","imported_by":"admin"}],"next_after":2}`,
			"VERSION  WHEN              BY   SOURCE  EXTERNAL ID\n" +
				"v1       2024-01-01 10:30  ana  git     g-1\n" +
				"v2       2024-01-02 00:00  -    -       g-2\n" +
				"more: --after 2\n"},
		{"history empty", history, archived, `{"tenant":"","name":"a","versions":[]}`, "no versions\n"},
	} {
		var out bytes.Buffer
		if c.c.PrintArgs == nil {
			t.Fatalf("%s: no PrintArgs", c.name)
		}
		if err := c.c.PrintArgs(&out, c.v, []byte(c.body)); err != nil || out.String() != c.want {
			t.Errorf("%s: %v\n%s\nwant\n%s", c.name, err, out.String(), c.want)
		}
	}
}
