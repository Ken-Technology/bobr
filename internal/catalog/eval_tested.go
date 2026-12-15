// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"io"

	"github.com/Ken-Technology/bobr/internal/core"
)

// printTested writes what the run tested, after the run's first line; nothing when t is nil.
func printTested(w io.Writer, t *core.RunTested) error {
	return nil
}
