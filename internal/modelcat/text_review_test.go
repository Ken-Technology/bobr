// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestReviewOpenedText(t *testing.T) {
	for _, c := range []struct{ data, want string }{
		{`{"run_id": 41, "source": "vendors", "opened": 3, "kinds": {"unmatched": 3}}`,
			"Run 41 of source vendors opened 3 review items: 3 unmatched.\nSee them: bobr catalog review list"},
		{`{"run_id": 7, "source": "demo", "opened": 3, "kinds": {"unmatched": 2, "guard": 1}}`,
			"Run 7 of source demo opened 3 review items: 1 guard, 2 unmatched.\nSee them: bobr catalog review list"},
		{`{"run_id": 9, "source": "vendors", "opened": 1, "kinds": {"unmatched": 1}}`,
			"Run 9 of source vendors opened 1 review item: 1 unmatched.\nSee them: bobr catalog review list"},
	} {
		if got := texts["review.opened"](core.Notice{Type: "review.opened", Subject: "run:1", Data: []byte(c.data)}); got != c.want {
			t.Errorf("text of %s:\n%s\nwant:\n%s", c.data, got, c.want)
		}
	}
}
