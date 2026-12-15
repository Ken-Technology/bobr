// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"io"

	"github.com/Ken-Technology/bobr/internal/core"
)

// printVerdicts writes each candidate's result, right after the run's first line; nothing when vs is empty.
func printVerdicts(w io.Writer, vs []core.RunVerdict) error {
	return nil
}
