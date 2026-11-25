// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// judgexPost posts body to /score with the header pairs and returns the status and the read body.
func judgexPost(t *testing.T, v *Vendor, body string, header ...string) (int, []byte) {
	t.Helper()
	req, _ := http.NewRequest("POST", v.URL+"/score", strings.NewReader(body))
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func TestJudgeXDefaultAnswer(t *testing.T) {
	v := Start(t)
	status, raw := judgexPost(t, v, `{"subjects": [{"ref": "c1", "text": "a"}, {"ref": "c2", "text": "b"}],
		"checks": [{"name": "b2b", "ask": "Sells to businesses?"}]}`)
	var out struct {
		Results []struct {
			Ref  string  `json:"ref"`
			Name string  `json:"name"`
			P    float64 `json:"p"`
		} `json:"results"`
		Billing struct {
			Credits float64 `json:"credits"`
		} `json:"billing"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || status != http.StatusOK {
		t.Fatalf("%d %v: %s", status, err, raw)
	}
	if len(out.Results) != 2 || out.Billing.Credits != 2 {
		t.Fatalf("answer %s", raw)
	}
	for i, ref := range []string{"c1", "c2"} {
		if r := out.Results[i]; r.Ref != ref || r.Name != "b2b" || r.P != 0.8 {
			t.Fatalf("result %d: %+v", i, r)
		}
	}

	if status, raw := judgexPost(t, v, `not json`); status != http.StatusBadRequest || !strings.Contains(string(raw), `"error"`) {
		t.Fatalf("a bad body: %d %s", status, raw)
	}
}

func TestJudgeXKey(t *testing.T) {
	v := Start(t)
	v.Key = "k-j"
	body := `{"subjects": [{"ref": "a", "text": "x"}], "checks": [{"name": "q", "ask": "?"}]}`
	if status, raw := judgexPost(t, v, body, "X-Judge-Key", "k-j"); status != http.StatusOK {
		t.Fatalf("with the key: %d %s", status, raw)
	}
	if status, raw := judgexPost(t, v, body); status != http.StatusUnauthorized || !strings.Contains(string(raw), "fake vendor error 401") {
		t.Fatalf("with no key: %d %s", status, raw)
	}
}
