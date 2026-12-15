// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"time"
)

func init() {
	register(Command{
		Path:    []string{"status"},
		Summary: "Show whether bobr serves your project, its last change, and when it stops sending to a vendor that keeps failing. Liveness probes use GET /healthz, which does not read the database",
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: "/admin/v1/status"}, nil
		},
		Print: func(w io.Writer, body []byte) error {
			var s struct {
				Ready        bool   `json:"ready"`
				Version      string `json:"version"`
				Project      string `json:"project"`
				LastChangeID int64  `json:"last_change_id"`
				Breaker      *struct {
					Failures         int   `json:"failures"`
					CoolDownMS       int64 `json:"cool_down_ms"`
					VendorCoolDownMS int64 `json:"vendor_cool_down_ms"`
					MaxOpenMS        int64 `json:"max_open_ms"`
				} `json:"breaker"`
			}
			if err := json.Unmarshal(body, &s); err != nil {
				return err
			}
			_, err := fmt.Fprintf(w, "ready: %t\nproject: %s\nversion: %s\nlast change: %d\n", s.Ready, s.Project, s.Version, s.LastChangeID)
			if err == nil && s.Breaker != nil {
				b := s.Breaker
				_, err = fmt.Fprintf(w, "circuit: opens after %d failures in a row for %s; a billing or key failure skips the vendor for %s; never open over %s\n",
					b.Failures, shortDuration(b.CoolDownMS), shortDuration(b.VendorCoolDownMS), shortDuration(b.MaxOpenMS))
			}
			return err
		},
	})
}

// shortDuration is ms as "1h", "5m" when whole, else as time.Duration writes it ("30s", "1.5s").
func shortDuration(ms int64) string {
	d := time.Duration(ms) * time.Millisecond
	switch {
	case d > 0 && d%time.Hour == 0:
		return fmt.Sprintf("%dh", d/time.Hour)
	case d > 0 && d%time.Minute == 0:
		return fmt.Sprintf("%dm", d/time.Minute)
	}
	return d.String()
}
