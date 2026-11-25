// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestMuteFor(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"1m": time.Minute, "90m": 90 * time.Minute, "1h": time.Hour, "7d": 7 * 24 * time.Hour, "30d": 30 * 24 * time.Hour, "720h": 720 * time.Hour,
	} {
		if got, err := muteFor(in); err != nil || got != want {
			t.Errorf("muteFor(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "soon", "59s", "0d", "-1d", "31d", "721h", "1.5d", "d", "-5m"} {
		if _, err := muteFor(in); err == nil || err.Error() != "--for takes a duration from 1m to 30d, like 1h or 7d" {
			t.Errorf("muteFor(%q): %v, want the --for error", in, err)
		}
	}
}

func TestAlertMuteRequest(t *testing.T) {
	cmd, _, ok := Find([]string{"alert", "mute"})
	if !ok || !cmd.Write || !cmd.NeedsReason {
		t.Fatalf("alert mute: %+v", cmd)
	}
	before := time.Now().UTC()
	req, err := cmd.Prepare(Values{"name": "support-errors", "for": "2h", "reason": "deploy"})
	if err != nil {
		t.Fatal(err)
	}
	patch, _ := req.Body.(map[string]any)["patch"].(map[string]any)
	until, err := time.Parse(time.RFC3339, patch["muted_until"].(string))
	if req.Method != "PATCH" || req.Path != "/admin/v1/objects/alert/support-errors" || err != nil || patch["mute_reason"] != "deploy" ||
		until.Before(before.Add(2*time.Hour-time.Second)) || until.After(time.Now().Add(2*time.Hour)) || until.Location() != time.UTC {
		t.Fatalf("request %+v (until %v, %v)", req, until, err)
	}
	if _, err := cmd.Prepare(Values{"name": "support-errors", "for": "31d", "reason": "deploy"}); err == nil {
		t.Fatal("--for 31d built a request")
	}
}

func TestPrintAlertStatus(t *testing.T) {
	future := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	body := `{"alerts":[
		{"name":"a-firing","spec":{"measure":"errors"},"states":[
			{"series":"fake-a","state":"firing","value":0.8,"calls":10,"since":"2026-03-04T10:00:00Z"},
			{"series":"fake-b","state":"ok","value":0.1,"calls":12,"since":"2026-03-04T09:00:00Z"}],"over_limit":false,"where_error":""},
		{"name":"b-quiet","spec":{"muted_until":"` + future + `"},"states":[],"over_limit":false,"where_error":""},
		{"name":"c-bad","spec":{},"states":[],"over_limit":false,"where_error":"unknown key nope"},
		{"name":"d-off","spec":{"disabled":true},"states":[],"over_limit":false,"where_error":""},
		{"name":"e-late","spec":{},"states":[],"over_limit":true,"where_error":""}]}`
	var out bytes.Buffer
	if err := printAlertStatus(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	want := [][]string{
		{"ALERT", "STATE", "SERIES", "VALUE", "CALLS", "SINCE"},
		{"a-firing", "firing", "fake-a", "0.8", "10", "2026-03-04T10:00:00Z"},
		{"a-firing", "ok", "fake-b", "0.1", "12", "2026-03-04T09:00:00Z"},
		{"b-quiet", "no", "data", "(muted)", "-"},
		{"c-bad", "bad", "filter:", "unknown", "key", "nope", "-"},
		{"d-off", "off", "-"},
		{"e-late", "not", "evaluated", "-"},
	}
	if len(lines) != len(want) {
		t.Fatalf("status:\n%s", out.String())
	}
	for i, w := range want {
		if f := strings.Fields(lines[i]); len(f) < len(w) || strings.Join(f[:len(w)], " ") != strings.Join(w, " ") {
			t.Errorf("line %d %q, want it to start %q", i, lines[i], w)
		}
	}
}

func TestPrintAlertEvents(t *testing.T) {
	body := `{"events":[{"id":2,"series":"","from":"firing","to":"resolved","value":0.1,"threshold":0.5,"at":"2026-03-04T10:05:00Z",
		"channels":{"slack":"channel slack does not exist","hook":"ok"}},
		{"id":1,"series":"fake-a","from":"ok","to":"pending","value":0.8,"threshold":0.5,"at":"2026-03-04T10:00:00Z","channels":{}}]}`
	var out bytes.Buffer
	if err := printAlertEvents(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 || strings.Join(strings.Fields(lines[0]), " ") != "AT SERIES FROM TO VALUE THRESHOLD CHANNELS" ||
		strings.Join(strings.Fields(lines[1]), " ") != "2026-03-04T10:05:00Z - firing resolved 0.1 0.5 hook=ok,slack=channel slack does not exist" ||
		strings.Join(strings.Fields(lines[2]), " ") != "2026-03-04T10:00:00Z fake-a ok pending 0.8 0.5 -" {
		t.Fatalf("events:\n%s", out.String())
	}
}

func TestAlertNumber(t *testing.T) {
	for v, want := range map[float64]string{0.8: "0.8", 5.2e6: "5200000", 1234567: "1234570", 0.000012345678: "0.0000123457"} {
		if got := alertNumber(v); got != want {
			t.Errorf("alertNumber(%v) = %q, want %q", v, got, want)
		}
	}
}
