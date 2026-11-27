// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/url"
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// traceWhere writes each v1 filter as one exact eq filter: a space, a comma, a colon and a trailing * stay inside
// their value; a double quote, a backslash or a line break is refused.
func TestTraceWhere(t *testing.T) {
	q, _ := url.ParseQuery("userId=user-7&name=invoke_agent%20support-bot&tags=a,b&tags=c:d&tags=e*&sessionId=s%201" +
		"&release=1.4.0&environment=staging&environment=production")
	text, err := traceWhere(q)
	if err != nil {
		t.Fatal(err)
	}
	got, err := traces.ParseWhere(text)
	if err != nil {
		t.Fatalf("%s: %v", text, err)
	}
	eq := func(key string, v ...string) core.Filter { return core.Filter{Key: key, Op: core.FilterEq, Values: v} }
	want := []core.Filter{eq("user", "user-7"), eq("name", "invoke_agent support-bot"), eq("session", "s 1"), eq("release", "1.4.0"),
		eq("tag", "a,b"), eq("tag", "c:d"), eq("tag", "e*"), eq("environment", "staging", "production")}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s\n got %+v\nwant %+v", text, got, want)
	}
	if text, err := traceWhere(url.Values{}); err != nil || text != "" {
		t.Errorf("no filter: %q %v", text, err)
	}
	for _, bad := range []url.Values{{"userId": {`a"b`}}, {"name": {`a\b`}}, {"tags": {"a\nb"}}, {"environment": {"Prod"}},
		{"environment": {"a,b"}}, {"sessionId": {"x\r"}}} {
		if _, err := traceWhere(bad); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("%v: %v, want ErrInvalid", bad, err)
		}
	}
	if _, err := traceWhere(url.Values{"userId": {`a"b`}}); err == nil || err.Error() != "userId must not hold a double quote, a backslash or a line break" {
		t.Errorf("a double quote: %v", err)
	}
}
