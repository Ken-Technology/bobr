// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// printExemptions prints one line per exempt entry of a budget object: models, until, and live or expired at now.
// It prints nothing for another kind or a budget with no entry.
func printExemptions(w io.Writer, o core.Object, now time.Time) error {
	if o.Kind != core.KindBudget {
		return nil
	}
	var spec core.BudgetSpec
	if err := json.Unmarshal(o.Spec, &spec); err != nil {
		return nil // the spec is printed above as it is
	}
	for _, e := range spec.Exempt {
		state := "live"
		if !now.Before(e.Until) {
			state = "expired"
		}
		if _, err := fmt.Fprintf(w, "exempt: %s until %s (%s)\n", strings.Join(e.Models, ", "), e.Until.UTC().Format(time.RFC3339), state); err != nil {
			return err
		}
	}
	return nil
}
