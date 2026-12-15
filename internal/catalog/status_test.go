// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"testing"
)

func TestStatusPrint(t *testing.T) {
	c, rest, ok := Find([]string{"status"})
	if !ok || len(rest) != 0 {
		t.Fatal("no command status")
	}
	const head = `"ready":true,"version":"1.2.3","project":"demo","last_change_id":7,"skipped_objects":[]`
	const four = "ready: true\nproject: demo\nversion: 1.2.3\nlast change: 7\n"
	for body, want := range map[string]string{
		"{" + head + "}": four,
		"{" + head + `,"breaker":{"failures":5,"cool_down_ms":30000,"vendor_cool_down_ms":300000,"max_open_ms":3600000,"slow_timeout_ms":5000}}`: four +
			"circuit: opens after 5 failures in a row for 30s; a billing or key failure skips the vendor for 5m; never open over 1h\n",
		"{" + head + `,"breaker":{"failures":3,"cool_down_ms":1500,"vendor_cool_down_ms":5400000,"max_open_ms":7200000,"slow_timeout_ms":5000}}`: four +
			"circuit: opens after 3 failures in a row for 1.5s; a billing or key failure skips the vendor for 90m; never open over 2h\n",
	} {
		var out bytes.Buffer
		if err := c.Print(&out, []byte(body)); err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		if out.String() != want {
			t.Fatalf("%s:\ngot  %q\nwant %q", body, out.String(), want)
		}
	}
}

func TestShortDuration(t *testing.T) {
	for ms, want := range map[int64]string{
		0: "0s", 500: "500ms", 1500: "1.5s", 30000: "30s", 60000: "1m", 90000: "1m30s",
		300000: "5m", 3600000: "1h", 5400000: "90m", 7200000: "2h",
	} {
		if got := shortDuration(ms); got != want {
			t.Errorf("shortDuration(%d) = %q, want %q", ms, got, want)
		}
	}
}
