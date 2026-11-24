// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"encoding/json"

	"github.com/Ken-Technology/bobr/internal/core"
)

// checkPrivacyWrite refuses a registry write that leaves a privacy claim or requirement the project may not hold.
// before and after are the project's live objects without and with the write; changed are its puts. Task 04 of
// the tenancy workstream fills it; until then it passes every write.
func checkPrivacyWrite(before, after map[objKey]json.RawMessage, changed []core.PutObject) error {
	return nil
}
