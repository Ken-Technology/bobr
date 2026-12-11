// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// TestMappedImageRefusalIsBilled runs the mapped adapter's native-image example (numbered reference fields,
// {model_path}, the vendor's cost, refuse) through POST /v1/images/edits: an answer is priced at the vendor's
// cost, and a 200 answer the vendor flags as unsafe ends the call refused with that cost still on its row.
func TestMappedImageRefusalIsBilled(t *testing.T) {
	var mu sync.Mutex
	var paths, bodies []string
	answer := `{"images": ["data:image/png;base64,aGk="], "nsfw_content_detected": [false], "inference_status": {"status": "succeeded", "cost": 0.0179}}`
	vendor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		paths, bodies = append(paths, r.URL.EscapedPath()), append(bodies, string(body))
		a := answer
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, a)
	}))
	t.Cleanup(vendor.Close)

	raw, err := os.ReadFile("../adapter/mapped/testdata/deepinfra_native.json")
	if err != nil {
		t.Fatal(err)
	}
	var spec core.VendorSpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	spec.BaseURL, spec.KeyRef = vendor.URL, "img-native"
	specJSON, _ := json.Marshal(spec)

	srv := servertest.Start(t)
	put(t, srv, "vendor", "img-native", string(specJSON))
	srv.MustCLI(t, "vendor", "key", "set", "img-native", "--value", "k")
	put(t, srv, "model", "flux-edit", `{"types":["image"],"route":[{"vendors":[{"vendor":"img-native","vendor_model":"black-forest-labs/FLUX-2-dev"}]}]}`)
	srv.MustCLI(t, "price", "set", "flux-edit", "--per-unit", "0.04", "--unit-kind", "image")
	srv.MustCLI(t, "group", "add", "art")
	srv.MustCLI(t, "op", "add", "art.edit", "--group", "art", "--type", "image", "--model", "flux-edit")

	ref := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\nreference"))
	edit := `{"model":"flux-edit","prompt":"put the logo on the mug","size":"1024x768","images":[{"image_url":"` + ref + `"}]}`

	resp, body := srv.Do(t, "POST", "/v1/images/edits", edit, core.HeaderOperation, "art.edit")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("edit: %d %s", resp.StatusCode, body)
	}
	wantBody := `{"height":768,"input_image_1":"` + ref + `","prompt":"put the logo on the mug","width":1024}`
	mu.Lock()
	if len(paths) != 1 || paths[0] != "/v1/inference/black-forest-labs/FLUX-2-dev" || bodies[0] != wantBody {
		t.Fatalf("the vendor got %v %v", paths, bodies)
	}
	answer = `{"images": ["data:image/png;base64,aGk="], "nsfw_content_detected": [true], "inference_status": {"status": "succeeded", "cost": 0.0179}}`
	mu.Unlock()
	if row := oneRow(t, srv, resp); row.Status != "ok" || row.Usage.Units != 1 || row.CostUSD != 0.0179 || row.CostSource != core.CostVendorReported {
		t.Fatalf("row %+v", row)
	}

	resp, body = srv.Do(t, "POST", "/v1/images/edits", edit, core.HeaderOperation, "art.edit")
	if resp.StatusCode == http.StatusOK {
		t.Fatalf("flagged: %d %s", resp.StatusCode, body)
	}
	row := oneRow(t, srv, resp)
	if row.Status != "error" || row.ErrorKind != core.ErrRefused || row.ErrorMessage != "the vendor flagged the image as unsafe" ||
		row.CostUSD != 0.0179 || row.CostSource != core.CostVendorReported {
		t.Fatalf("flagged row %+v", row)
	}
}
