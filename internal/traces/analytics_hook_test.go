// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces_test

import (
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/analytics"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// The traces grain of the analytics engine reads the trace filter of this package, through the hooks its init sets.
func TestAnalyticsHooks(t *testing.T) {
	if analytics.ParseTraceWhere == nil || analytics.TraceWhereSQL == nil {
		t.Fatal("the analytics hooks are not set")
	}
	got, err := analytics.ParseTraceWhere("tool:refund")
	want, werr := traces.ParseWhere("tool:refund")
	if err != nil || werr != nil || !reflect.DeepEqual(got, want) || len(got) != 1 || got[0].Key != "tool" {
		t.Fatalf("ParseTraceWhere(tool:refund) = %+v %v, want %+v %v", got, err, want, werr)
	}
	var a, b []any
	sql, err := analytics.TraceWhereSQL("t", got, &a)
	wsql, werr := traces.WhereSQL("t", want, &b)
	if err != nil || werr != nil || sql != wsql || sql != "t.tools && $1::text[]" || !reflect.DeepEqual(a, b) {
		t.Fatalf("TraceWhereSQL = %q %v %v, want %q %v", sql, a, err, wsql, b)
	}
}
