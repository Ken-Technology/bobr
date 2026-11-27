// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package tenancy

import "net/http"

// VerifyClient is the client v sends a key check with.
func VerifyClient(v HTTPVerifier) *http.Client { return v.client() }
