// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"time"
)

// VendorAuthFailure is one vendor whose calls with bobr's own key fail with error kind auth: since its last ok call
// with that key, within the window asked for.
type VendorAuthFailure struct {
	Vendor      string
	First, Last time.Time // the first and the last failure
	Calls       int64     // failed attempts
	HTTPStatus  int       // of the last failure; 0 when the vendor answered none
}

// VendorKeyStore is the ledger read behind the inbox's vendor_key kind.
type VendorKeyStore interface {
	// VendorAuthFailures answers, per live vendor of project in name order, the gateway attempts paid by the operator
	// that failed with error kind auth after the vendor's last ok gateway attempt paid by the operator, both counted
	// from since. A vendor with none is left out.
	VendorAuthFailures(ctx context.Context, project string, since time.Time) ([]VendorAuthFailure, error)
}
