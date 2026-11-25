// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"encoding/json"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"
)

func TestEvalFakeWireDefaults(t *testing.T) {
	v := Start(t)
	v.Key = "k-w1"
	body := `{"model":"judge-1","items":[{"id":"c1","text":"a"},{"id":"c2","text":"b"}],"questions":[
		{"id":"b","kind":"boolean","instructions":"?"},
		{"id":"c","kind":"choice","instructions":"?","options":["x","y","z"]},
		{"id":"s3","kind":"score","instructions":"?","levels":["low","medium","high"]},
		{"id":"s4","kind":"score","instructions":"?","levels":["l1","l2","l3","l4"]}]}`
	post := func(key string) (int, []byte) {
		t.Helper()
		req, _ := http.NewRequest("POST", v.URL+"/wire/evaluate", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+key)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, b
	}

	status, raw := post("k-w1")
	var out struct {
		Verdicts []struct {
			Item    string `json:"item"`
			Answers []struct {
				Question      string             `json:"question"`
				Kind          string             `json:"kind"`
				Boolean       *bool              `json:"boolean"`
				Probability   *float64           `json:"probability"`
				Choice        string             `json:"choice"`
				Probabilities map[string]float64 `json:"probabilities"`
				Confidence    *float64           `json:"confidence"`
				Score         *float64           `json:"score"`
				Level         string             `json:"level"`
			} `json:"answers"`
		} `json:"verdicts"`
		Usage struct {
			Units    float64 `json:"units"`
			UnitKind string  `json:"unit_kind"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || status != http.StatusOK {
		t.Fatalf("%d %v: %s", status, err, raw)
	}
	if out.Usage.Units != 800 || out.Usage.UnitKind != "vendor_unit" || len(out.Verdicts) != 2 ||
		out.Verdicts[0].Item != "c1" || out.Verdicts[1].Item != "c2" {
		t.Fatalf("answer %s", raw)
	}
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	for _, v := range out.Verdicts {
		a := v.Answers
		if len(a) != 4 {
			t.Fatalf("answers %s", raw)
		}
		if a[0].Question != "b" || a[0].Kind != "boolean" || a[0].Boolean == nil || !*a[0].Boolean || *a[0].Probability != 0.9 {
			t.Fatalf("boolean %+v", a[0])
		}
		if p := a[1].Probabilities; a[1].Choice != "x" || *a[1].Confidence != 0.7 || p["x"] != 0.7 || !near(p["y"], 0.15) || !near(p["z"], 0.15) {
			t.Fatalf("choice %+v", a[1])
		}
		if p := a[2].Probabilities; *a[2].Score != 1 || a[2].Level != "medium" || p["medium"] != 0.6 || !near(p["low"], 0.2) || !near(p["high"], 0.2) {
			t.Fatalf("score of 3 %+v", a[2])
		}
		if p := a[3].Probabilities; *a[3].Score != 1 || a[3].Level != "l2" || p["l2"] != 0.6 || !near(p["l1"], 0.4/3) || !near(p["l4"], 0.4/3) {
			t.Fatalf("score of 4 %+v", a[3])
		}
	}

	status, raw = post("k-wrong")
	var e struct {
		Error struct {
			Kind    string `json:"kind"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &e); err != nil || status != http.StatusUnauthorized || e.Error.Kind != "auth" || e.Error.Message == "" {
		t.Fatalf("wrong key: %d %s", status, raw)
	}
	if r := v.Requests(); len(r) != 2 || r[0].Path != "/wire/evaluate" || r[0].Pattern != "POST /wire/evaluate" {
		t.Fatalf("requests %+v", r)
	}
}
