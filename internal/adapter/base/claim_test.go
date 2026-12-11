// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package base_test

import (
	"encoding/json"
	"testing"

	"github.com/Ken-Technology/bobr/internal/adapter/base"
)

// WithClaimBody adds only what is missing, keeps a field written with the same value, and refuses any doubt.
func TestWithClaimBody(t *testing.T) {
	body := []byte(`{"a":{"x":1,"y":[true,"s"]},"n":9007199254740993}`)
	for _, c := range []struct {
		extra, want, err string
	}{
		{extra: `{}`, want: string(body)},
		{extra: `{"b":"on"}`, want: `{"a":{"x":1,"y":[true,"s"]},"b":"on","n":9007199254740993}`},
		{extra: `{"a":{"y":[true,"s"],"x":1}}`, want: `{"a":{"x":1,"y":[true,"s"]},"n":9007199254740993}`},
		{extra: `{"a":{"x":2,"y":[true,"s"]}}`, err: "writes a, which a privacy claim sets to another value"},
		{extra: `{"n":9007199254740992}`, err: "writes n, which a privacy claim sets to another value"},
		{extra: `{"a":{"x":1.0,"y":[true,"s"]}}`, err: "writes a, which a privacy claim sets to another value"},
	} {
		var extra map[string]json.RawMessage
		if err := json.Unmarshal([]byte(c.extra), &extra); err != nil {
			t.Fatal(err)
		}
		got, err := base.WithClaimBody(body, extra)
		if c.err != "" {
			if err == nil || err.Error() != c.err {
				t.Errorf("%s: %s, %v; want error %q", c.extra, got, err, c.err)
			}
			continue
		}
		if err != nil || string(got) != c.want {
			t.Errorf("%s: %s, %v; want %s", c.extra, got, err, c.want)
		}
	}
	if _, err := base.WithClaimBody(body, map[string]json.RawMessage{"b": json.RawMessage(`on`)}); err == nil ||
		err.Error() != "cannot add b, which a privacy claim sets: its value is not JSON" {
		t.Errorf("a value that is not JSON: %v", err)
	}
	if _, err := base.WithClaimBody([]byte(`[1]`), map[string]json.RawMessage{"b": json.RawMessage(`1`)}); err == nil {
		t.Error("a body that is not an object: no error")
	}
}
