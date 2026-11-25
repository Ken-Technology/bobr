// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// opSetBody builds op set support.reply with the given flags and returns its JSON body.
func opSetBody(t *testing.T, flags Values) string {
	t.Helper()
	v := Values{"name": "support.reply", "reason": "r"}
	for k, x := range flags {
		v[k] = x
	}
	req, err := mustFind(t, "op", "set").Prepare(v)
	if err != nil {
		t.Fatalf("op set %v: %v", flags, err)
	}
	body, _ := json.Marshal(req.Body)
	return string(body)
}

func TestOpSetCacheFlags(t *testing.T) {
	for _, c := range []struct {
		flags Values
		want  string
	}{
		{Values{"cache-response": "on", "cache-ttl": "1h"}, `{"patch":{"settings":{"cache":{"response":true,"ttl_seconds":3600}}}}`},
		{Values{"cache-response": "off"}, `{"patch":{"settings":{"cache":{"response":false}}}}`},
		{Values{"cache-hold": "0"}, `{"patch":{"settings":{"cache":{"hold_ms":0}}}}`},
		{Values{"cache-hold": "1500ms"}, `{"patch":{"settings":{"cache":{"hold_ms":1500}}}}`},
		{Values{"cache-ttl": "7d"}, `{"patch":{"settings":{"cache":{"ttl_seconds":604800}}}}`},
		{Values{"cache-ttl": "0"}, `{"patch":{"settings":{"cache":{"ttl_seconds":0}}}}`},
		{Values{"cache-ignore": []string{"user_ref", "trace"}}, `{"patch":{"settings":{"cache":{"ignore_fields":["user_ref","trace"]}}}}`},
		{Values{"cache-ignore": []string{""}}, `{"patch":{"settings":{"cache":{"ignore_fields":null}}}}`},
		{Values{"cache-scope": "project", "cache-plan": "off", "cache-sampling": "on", "cache-buckets": 3, "cache-predict": "off"},
			`{"patch":{"settings":{"cache":{"buckets":3,"plan":"off","predict":false,"sampling":true,"scope":"project"}}}}`},
		{Values{"cache-buckets": 0}, `{"patch":{"settings":{"cache":{"buckets":0}}}}`},
		{Values{"temperature": 0, "cache-response": "on"}, `{"patch":{"settings":{"cache":{"response":true},"temperature":0}}}`},
	} {
		if got := opSetBody(t, c.flags); got != c.want {
			t.Errorf("op set %v:\n got %s\nwant %s", c.flags, got, c.want)
		}
	}
}

// TestVariantSetCacheFlags: variant set's merge patch holds exactly the cache flags given, false, 0 and a cleared
// list written out, so it can turn a variant's cache off.
func TestVariantSetCacheFlags(t *testing.T) {
	for _, c := range []struct {
		flags Values
		want  string
	}{
		{Values{"cache-response": "off"}, `{"settings":{"cache":{"response":false}}}`},
		{Values{"cache-hold": "0"}, `{"settings":{"cache":{"hold_ms":0}}}`},
		{Values{"cache-ttl": "0"}, `{"settings":{"cache":{"ttl_seconds":0}}}`},
		{Values{"cache-ignore": []string{""}}, `{"settings":{"cache":{"ignore_fields":null}}}`},
		{Values{"cache-response": "on", "cache-ttl": "1h", "temperature": 0},
			`{"settings":{"cache":{"response":true,"ttl_seconds":3600},"temperature":0}}`},
	} {
		v := Values{"op": "support.reply", "name": "b"}
		for k, x := range c.flags {
			v[k] = x
		}
		req, err := mustFind(t, "variant", "set").Prepare(v)
		if err != nil {
			t.Errorf("variant set %v: %v", c.flags, err)
			continue
		}
		if body, _ := json.Marshal(req.Body); string(body) != c.want {
			t.Errorf("variant set %v:\n got %s\nwant %s", c.flags, body, c.want)
		}
	}
	if _, err := mustFind(t, "variant", "set").Prepare(Values{"op": "support.reply", "name": "b", "cache-response": "maybe"}); err == nil ||
		!strings.Contains(err.Error(), "--cache-response") {
		t.Errorf("variant set --cache-response maybe: %v, want an error naming the flag", err)
	}
	// With no flag, the message names the cache flags too.
	_, err := mustFind(t, "variant", "set").Prepare(Values{"op": "support.reply", "name": "b"})
	for _, name := range cacheArgs {
		if err == nil || !strings.Contains(err.Error(), "--"+name) {
			t.Errorf("variant set with no flag leaves out --%s: %v", name, err)
		}
	}
}

func TestCacheFlagErrors(t *testing.T) {
	for _, c := range []struct {
		flag, value string
	}{
		{"cache-response", "maybe"}, {"cache-sampling", "yes"}, {"cache-predict", "ON"},
		{"cache-ttl", "5x"}, {"cache-ttl", "1.5s"}, {"cache-ttl", "-1h"}, {"cache-ttl", "1.5d"},
		{"cache-hold", "2h3"}, {"cache-hold", "1.5ms"},
	} {
		for _, words := range [][]string{{"op", "set"}, {"op", "add"}, {"group", "add"}, {"override", "add"}} {
			v := Values{"name": "x", "group": "g", "reason": "r", c.flag: c.value}
			if _, err := mustFind(t, words...).Prepare(v); err == nil || !strings.Contains(err.Error(), "--"+c.flag) {
				t.Errorf("%s --%s %q: %v, want an error naming --%s", words, c.flag, c.value, err, c.flag)
			}
		}
	}
	if _, err := mustFind(t, "op", "set").Prepare(Values{"name": "x", "reason": "r", "cache-ignore": []string{"", "a"}}); err == nil ||
		!strings.Contains(err.Error(), "--cache-ignore") {
		t.Errorf("--cache-ignore '' --cache-ignore a: %v", err)
	}
	// op set with no flag names every flag, the cache flags included.
	_, err := mustFind(t, "op", "set").Prepare(Values{"name": "support.reply", "reason": "r"})
	if err == nil || !strings.HasPrefix(err.Error(), "give at least one of") {
		t.Fatalf("op set with no flag: %v", err)
	}
	for _, a := range settingsArgs {
		if !strings.Contains(err.Error(), "--"+a.Name) {
			t.Errorf("the message leaves out --%s: %v", a.Name, err)
		}
	}
	for _, name := range cacheArgs {
		if !strings.Contains(err.Error(), "--"+name) {
			t.Errorf("the message leaves out --%s", name)
		}
	}
}

func TestAddCommandsTakeCacheFlags(t *testing.T) {
	flags := Values{"cache-response": "on", "cache-scope": "project"}
	for _, c := range []struct {
		words []string
		v     Values
		want  string
	}{
		{[]string{"op", "add"}, Values{"name": "x", "group": "g"},
			`{"expected_version":0,"spec":{"group":"g","type":"chat","settings":{"cache":{"response":true,"scope":"project"}}}}`},
		{[]string{"group", "add"}, Values{"name": "g"},
			`{"expected_version":0,"spec":{"settings":{"cache":{"response":true,"scope":"project"}}}}`},
		{[]string{"override", "add"}, Values{"name": "o", "tenant": "t1", "op": "support.reply"},
			`{"expected_version":0,"spec":{"tenant":"t1","operation":"support.reply","settings":{"cache":{"response":true,"scope":"project"}}}}`},
	} {
		for k, x := range flags {
			c.v[k] = x
		}
		req, err := mustFind(t, c.words...).Prepare(c.v)
		if err != nil {
			t.Errorf("%s: %v", c.words, err)
			continue
		}
		if body, _ := json.Marshal(req.Body); string(body) != c.want {
			t.Errorf("%s body:\n got %s\nwant %s", c.words, body, c.want)
		}
	}
	// No cache flag writes no cache object; every flag lands in it.
	req, err := mustFind(t, "op", "add").Prepare(Values{"name": "x", "group": "g", "cache-ttl": "7d", "cache-hold": "2s",
		"cache-buckets": 3, "cache-ignore": []string{"trace"}, "cache-plan": "off", "cache-predict": "off", "cache-sampling": "on"})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(req.Body)
	want := `{"expected_version":0,"spec":{"group":"g","type":"chat","settings":{"cache":{"ttl_seconds":604800,"sampling":true,` +
		`"buckets":3,"ignore_fields":["trace"],"plan":"off","hold_ms":2000,"predict":false}}}}`
	if string(body) != want {
		t.Errorf("op add with every cache flag:\n got %s\nwant %s", body, want)
	}
	req, _ = mustFind(t, "op", "add").Prepare(Values{"name": "x", "group": "g"})
	if body, _ := json.Marshal(req.Body); strings.Contains(string(body), "cache") {
		t.Errorf("op add with no cache flag: %s", body)
	}
}

func TestCacheTime(t *testing.T) {
	now := time.Date(2026, 10, 20, 15, 4, 5, 0, time.FixedZone("x", 2*3600))
	for value, want := range map[string]string{
		"7d":                        "2026-10-13T13:04:05Z",
		"10m":                       "2026-10-20T12:54:05Z",
		"2026-10-01":                "2026-10-01T00:00:00Z",
		"2026-10-01T08:00:00Z":      "2026-10-01T08:00:00Z",
		"2026-10-01T08:00:00+02:00": "2026-10-01T08:00:00+02:00",
	} {
		got, err := cacheTime("since", value, now)
		if err != nil || got != want {
			t.Errorf("cacheTime(%q) = %q %v, want %q", value, got, err, want)
		}
	}
	for _, value := range []string{"soon", "-1h", "", "2026-13-01"} {
		if _, err := cacheTime("until", value, now); err == nil || !strings.Contains(err.Error(), "--until") {
			t.Errorf("cacheTime(%q): %v, want an error naming --until", value, err)
		}
	}
	if d, err := cacheDuration("cache-ttl", "7d"); err != nil || d != 7*24*time.Hour {
		t.Errorf("cacheDuration 7d = %v %v", d, err)
	}
	if d, err := cacheDuration("cache-hold", "1h30m"); err != nil || d != 90*time.Minute {
		t.Errorf("cacheDuration 1h30m = %v %v", d, err)
	}
}

func TestCacheWarnings(t *testing.T) {
	answer := func(settings string) []byte {
		return []byte(`{"object":{"kind":"operation","name":"support.reply","version":3,"spec":{"group":"support","settings":` +
			settings + `}},"change":{"id":9}}`)
	}
	const writeLine = "operation support.reply is now version 3 (change 9)\n"
	for _, c := range []struct {
		settings string
		warnings []string
	}{
		{`{"cache":{"response":true}}`, []string{warnCacheSampling}},
		{`{"temperature":0.7,"cache":{"response":true}}`, []string{warnCacheSampling}},
		{`{"temperature":0,"cache":{"response":true}}`, nil},
		{`{"cache":{"response":true,"sampling":true}}`, nil},
		{`{"cache":{"response":true,"buckets":3}}`, nil},
		{`{"cache":{"ttl_seconds":60}}`, nil},
		{`{"temperature":0,"cache":{"response":true,"scope":"project"}}`, []string{warnCacheScope}},
		{`{"cache":{"response":true,"scope":"project"}}`, []string{warnCacheSampling, warnCacheScope}},
		{`{"model":"small-1"}`, nil},
	} {
		var out bytes.Buffer
		if err := printSettingsWrite(&out, answer(c.settings)); err != nil {
			t.Fatal(err)
		}
		want := writeLine
		for _, w := range c.warnings {
			want += w + "\n"
		}
		if out.String() != want {
			t.Errorf("settings %s:\n got %q\nwant %q", c.settings, out.String(), want)
		}
	}
	// The add commands and op set print with it.
	for _, words := range [][]string{{"op", "add"}, {"op", "set"}, {"group", "add"}, {"override", "add"}} {
		var out bytes.Buffer
		if err := mustFind(t, words...).Print(&out, answer(`{"cache":{"response":true}}`)); err != nil || !strings.Contains(out.String(), "warning: the response cache is on") {
			t.Errorf("%s prints %q, %v", words, out.String(), err)
		}
	}
}
