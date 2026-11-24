// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package pool

import "net/http"

// RateLimitTransport wraps rt to read each vendor answer's rate-limit headers into the watch the
// request's context carries (core.ReportRateLimit). Until the budgets workstream builds it, it
// returns rt, nil included.
func RateLimitTransport(rt http.RoundTripper) http.RoundTripper { return rt }
