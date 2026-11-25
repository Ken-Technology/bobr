// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import "github.com/Ken-Technology/bobr/internal/core"

// Model and operation resolution. Observability task 10 fills it.

// resolve fills the row's model, vendor, vendor model, operation and group from the mapped span.
// This stub keeps the raw names; task 10 finds the bobr model through the routes.
func (in *Ingester) resolve(snap *core.Snapshot, m *mapped, row *core.CallRow) {
	raw := m.str(FieldModel)
	row.Model, row.VendorModel, row.Vendor = nameOf(raw), raw, nameOf(m.str(FieldProvider))
	row.Operation = operationName(m, nil)
}
