// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"testing"
)

// TestOpenAPIPlanShare: share is the part of the operation's traffic the whole test gets, both arms together
// (days = ceil(2n / (units per day x share))). So 1, every call of the operation in the test, is valid and is the
// default, as the CLI's --share is; 0 and anything above 1 are not.
func TestOpenAPIPlanShare(t *testing.T) {
	doc := loadDoc(t)
	op := doc.Paths.Value("/admin/v1/operations/{name}/plan").Get
	p := op.Parameters.GetByInAndName("query", "share")
	if p == nil || p.Schema == nil || p.Schema.Value == nil {
		t.Fatal("planExperiment has no query parameter share with a schema")
	}
	s := p.Schema.Value
	if got := fmt.Sprint(s.Default); got != "1" {
		t.Errorf("share defaults to %s, want 1", got)
	}
	for _, c := range []struct {
		v  float64
		ok bool
	}{{1, true}, {0.5, true}, {0.01, true}, {0, false}, {1.5, false}} {
		if err := s.VisitJSON(c.v); (err == nil) != c.ok {
			t.Errorf("share %v: valid %v (%v), want %v", c.v, err == nil, err, c.ok)
		}
	}
}
