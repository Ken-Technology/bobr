// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces

import "github.com/Ken-Technology/bobr/internal/analytics"

// The traces grain of the analytics engine filters with the trace filter. This package imports analytics, so
// analytics cannot import it: it reads the filter through two variables this init sets.
func init() {
	analytics.ParseTraceWhere = ParseWhere
	analytics.TraceWhereSQL = WhereSQL
}
