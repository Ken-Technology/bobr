// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"encoding/json"

	"github.com/Ken-Technology/bobr/internal/core"
)

// checkPickList refuses a registry write that leaves an allow-list (Settings.Picks) naming a model that does not
// exist or does not serve the operation, or over core.MaxPickModels. after is the project's live objects with
// the write; changed are its puts. Task 05 of the tenancy workstream fills it; until then it passes every write.
func checkPickList(after map[objKey]json.RawMessage, changed []core.PutObject) error {
	return nil
}
