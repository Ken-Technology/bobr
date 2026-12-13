// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// An image operation on an openai vendor runs end to end against the fake vendor's openai images format: the
// vendor gets only the fields the caller sent, the caller gets the images, and the row holds one unit per image,
// the size fact and the price table's cost.
func TestImageOpenAIEndToEnd(t *testing.T) {
	fv := fakevendor.Start(t)
	fv.Key = "sk-fake-a"
	srv := servertest.Start(t)
	for _, w := range [][3]string{
		{"PUT", "/admin/v1/objects/vendor/fake-a", `{"spec":{"adapter":"openai","base_url":"` + fv.URL + `/v1","key_ref":"fake-a"}}`},
		{"PUT", "/admin/v1/secrets/fake-a", `{"value":"sk-fake-a"}`},
		{"PUT", "/admin/v1/objects/model/img-x", `{"spec":{"types":["image"],"price":{"per_unit":0.04,"unit_kind":"image"},` +
			`"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"dall-e-3"}]}]}}`},
		{"PUT", "/admin/v1/objects/group/support", `{"spec":{}}`},
		{"PUT", "/admin/v1/objects/operation/art.make", `{"spec":{"group":"support","type":"image","settings":{"model":"img-x"}}}`},
	} {
		if resp, body := srv.Do(t, w[0], w[1], w[2], core.HeaderReason, "test"); resp.StatusCode != 200 && resp.StatusCode != 204 {
			t.Fatalf("%s %s: %d %s", w[0], w[1], resp.StatusCode, body)
		}
	}
	call := func(body string) (*http.Response, []byte) {
		t.Helper()
		return srv.Do(t, "POST", "/v1/images/generations", body, core.HeaderOperation, "art.make")
	}
	type answer struct {
		Data []map[string]string `json:"data"`
	}
	decode := func(body []byte) answer {
		t.Helper()
		var a answer
		if err := json.Unmarshal(body, &a); err != nil {
			t.Fatalf("%v: %s", err, body)
		}
		return a
	}

	t.Run("two b64_json images", func(t *testing.T) {
		resp, body := call(`{"model":"any","prompt":"a red cube","size":"1024x1792","n":2}`)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("image: %d %s", resp.StatusCode, body)
		}
		a := decode(body)
		if len(a.Data) != 2 {
			t.Fatalf("%d images, want 2: %s", len(a.Data), body)
		}
		for i, d := range a.Data {
			if d["b64_json"] == "" || d["url"] != "" {
				t.Errorf("image %d is %v, want a b64_json", i, d)
			}
		}

		reqs := fv.Requests()
		if len(reqs) != 1 || reqs[0].Method != "POST" || reqs[0].Path != "/v1/images/generations" {
			t.Fatalf("the fake got %d requests: %+v", len(reqs), reqs)
		}
		var got, want any
		_ = json.Unmarshal(reqs[0].Body, &got)
		_ = json.Unmarshal([]byte(`{"model":"dall-e-3","prompt":"a red cube","n":2,"size":"1024x1792"}`), &want)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("the fake got %s", reqs[0].Body)
		}

		id := resp.Header.Get(core.HeaderCallID)
		srv.Settle(t)
		rows, _, err := srv.Store.ListCalls(context.Background(), "demo", core.CallFilter{CallID: id})
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 {
			t.Fatalf("%d rows for call %q, want 1", len(rows), id)
		}
		row := rows[0]
		if row.Type != core.TypeImage || row.Status != "ok" || row.Usage.Units != 2 || row.Usage.UnitKind != core.UnitImage ||
			row.Usage.Facts[core.FactSize] != "1024x1792" || row.CostUSD != 0.08 || row.CostSource != core.CostPriceTable {
			t.Fatalf("row: type %s, status %s, units %v %s, facts %v, cost %v %s", row.Type, row.Status, row.Usage.Units,
				row.Usage.UnitKind, row.Usage.Facts, row.CostUSD, row.CostSource)
		}
	})

	t.Run("a URL image is passed through", func(t *testing.T) {
		before := len(fv.Requests())
		// The answer's URL is on the fake itself, which logs every request on any path: a fetch would show there.
		img := fv.URL + "/files/fake-0.png"
		fv.Script(fakevendor.Reply{Path: "/v1/images/generations", Body: `{"created":1700000000,"data":[{"url":"` + img + `"}]}`})
		resp, body := call(`{"model":"any","prompt":"p","response_format":"url"}`)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("image: %d %s", resp.StatusCode, body)
		}
		if a := decode(body); len(a.Data) != 1 || a.Data[0]["url"] != img || a.Data[0]["b64_json"] != "" {
			t.Fatalf("answer %s", body)
		}
		// One request reached the fake, the generation: the URL was never fetched, not even after the answer.
		srv.Settle(t)
		if reqs := fv.Requests(); len(reqs) != before+1 || reqs[before].Path != "/v1/images/generations" {
			t.Fatalf("the fake got %d more requests: %+v", len(reqs)-before, reqs[before:])
		}
	})

	t.Run("an edit goes to /images/edits with its references as sent", func(t *testing.T) {
		before := len(fv.Requests())
		// The reference URL is on the fake itself, which logs every request on any path: a fetch would show there.
		ref := fv.URL + "/files/ref.png?sig=s"
		resp, body := srv.Do(t, "POST", "/v1/images/edits", `{"model":"any","prompt":"a mug","n":2,`+
			`"images":[{"image_url":"data:image/png;base64,aGk="},{"image_url":"`+ref+`"}],"mask":{"image_url":"data:image/png;base64,aGk="}}`,
			core.HeaderOperation, "art.make")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("edit: %d %s", resp.StatusCode, body)
		}
		if a := decode(body); len(a.Data) != 2 || a.Data[0]["b64_json"] == "" {
			t.Fatalf("answer %s", body)
		}
		srv.Settle(t)
		reqs := fv.Requests()
		if len(reqs) != before+1 || reqs[before].Path != "/v1/images/edits" {
			t.Fatalf("the fake got %d more requests: %+v", len(reqs)-before, reqs[before:])
		}
		var got, want any
		_ = json.Unmarshal(reqs[before].Body, &got)
		_ = json.Unmarshal([]byte(`{"model":"dall-e-3","prompt":"a mug","n":2,"images":[{"image_url":"data:image/png;base64,aGk="},`+
			`{"image_url":"`+ref+`"}],"mask":{"image_url":"data:image/png;base64,aGk="}}`), &want)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("the fake got %s", reqs[before].Body)
		}
	})

	// The vendor gets every OpenAI image option the caller set, output_compression included, and the call bills
	// per image as one without them: compression changes the bytes, not the price.
	t.Run("the output options reach the vendor and bill as before", func(t *testing.T) {
		before := len(fv.Requests())
		options := `"n":2,"size":"1024x1024","quality":"high","output_format":"jpeg","output_compression":90,` +
			`"background":"opaque","moderation":"low","style":"vivid","user":"end-user-7"`
		resp, body := call(`{"model":"any","prompt":"a red cube",` + options + `}`)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("image: %d %s", resp.StatusCode, body)
		}
		srv.Settle(t)
		reqs := fv.Requests()
		if len(reqs) != before+1 || reqs[before].Path != "/v1/images/generations" {
			t.Fatalf("the fake got %d more requests: %+v", len(reqs)-before, reqs[before:])
		}
		var got, want any
		_ = json.Unmarshal(reqs[before].Body, &got)
		_ = json.Unmarshal([]byte(`{"model":"dall-e-3","prompt":"a red cube",`+options+`}`), &want)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("the fake got %s", reqs[before].Body)
		}
		rows, _, err := srv.Store.ListCalls(context.Background(), "demo", core.CallFilter{CallID: resp.Header.Get(core.HeaderCallID)})
		if err != nil || len(rows) != 1 {
			t.Fatalf("%d rows, %v", len(rows), err)
		}
		row := rows[0]
		facts := map[string]string{core.FactSize: "1024x1024", core.FactQuality: "high"}
		if row.Status != "ok" || row.Usage.Units != 2 || row.Usage.UnitKind != core.UnitImage || !reflect.DeepEqual(row.Usage.Facts, facts) ||
			row.CostUSD != 0.08 || row.CostSource != core.CostPriceTable {
			t.Fatalf("row: status %s, units %v %s, facts %v, cost %v %s", row.Status, row.Usage.Units, row.Usage.UnitKind,
				row.Usage.Facts, row.CostUSD, row.CostSource)
		}
	})

	// An edit sends the same options but style, which OpenAI's edits endpoint does not take.
	t.Run("an edit sends its output options but style", func(t *testing.T) {
		before := len(fv.Requests())
		resp, body := srv.Do(t, "POST", "/v1/images/edits", `{"model":"any","prompt":"a mug","images":[{"image_url":"data:image/png;base64,aGk="}],`+
			`"output_format":"webp","output_compression":0,"moderation":"auto","style":"natural","user":"end-user-7"}`,
			core.HeaderOperation, "art.make")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("edit: %d %s", resp.StatusCode, body)
		}
		srv.Settle(t)
		reqs := fv.Requests()
		if len(reqs) != before+1 || reqs[before].Path != "/v1/images/edits" {
			t.Fatalf("the fake got %d more requests: %+v", len(reqs)-before, reqs[before:])
		}
		var got, want any
		_ = json.Unmarshal(reqs[before].Body, &got)
		_ = json.Unmarshal([]byte(`{"model":"dall-e-3","prompt":"a mug","images":[{"image_url":"data:image/png;base64,aGk="}],`+
			`"output_format":"webp","output_compression":0,"moderation":"auto","user":"end-user-7"}`), &want)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("the fake got %s", reqs[before].Body)
		}
	})
}
