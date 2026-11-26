// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// embedItem is an embedding row of inputs.
func embedItem(id string, inputs ...string) core.BatchItem {
	return core.BatchItem{CustomID: id, Type: core.TypeEmbedding, Embed: &core.EmbedRequest{Input: inputs}}
}

// lastBody is the body of the last request the fake received.
func lastBody(t *testing.T, v *fakevendor.Vendor) []byte {
	t.Helper()
	reqs := v.Requests()
	if len(reqs) == 0 {
		t.Fatal("the fake received no request")
	}
	return reqs[len(reqs)-1].Body
}

// jsonMap is body as a JSON object.
func jsonMap(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("%s is not a JSON object: %v", body, err)
	}
	return m
}

// The differential test of the encoder: the body of an embeddings line is the body Embed sends for the same
// request and target, a field the tenancy layer adds included.
func TestEmbedLineMatchesSync(t *testing.T) {
	v, tg := batchVendor(t)
	tg.VendorModel = "e1"
	tg.ExtraBody = map[string]json.RawMessage{"store": json.RawMessage(`false`)}
	for _, req := range []*core.EmbedRequest{{Input: []string{"a", "bb", "ccc"}, Dimensions: 256}, {Input: nil}, {Input: []string{"x"}, Dimensions: -3}} {
		_, _ = New(http.DefaultClient).Embed(context.Background(), tg, req) // {Input: nil} is answered with no vector: an error here
		sync := lastBody(t, v)
		line, err := batchCodecs[core.TypeEmbedding].Encode(core.BatchItem{CustomID: "r0-1", Type: core.TypeEmbedding, Embed: req}, tg)
		if err != nil {
			t.Fatalf("%+v: %v", req, err)
		}
		if got, want := jsonMap(t, line), jsonMap(t, sync); !reflect.DeepEqual(got, want) {
			t.Fatalf("%+v: line body %s, Embed sent %s", req, line, sync)
		}
	}
	_, err := batchCodecs[core.TypeEmbedding].Encode(core.BatchItem{CustomID: "r0-1", Type: core.TypeEmbedding}, tg)
	if ve := vendorError(t, err); ve.Kind != core.ErrBadRequest {
		t.Fatalf("an item with no Embed: %+v", ve)
	}
}

// fakeEmbedAnswer is the fake's own answer to an embeddings request of inputs.
func fakeEmbedAnswer(t *testing.T, v *fakevendor.Vendor, inputs ...string) string {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"model": "e1", "input": inputs})
	req, err := http.NewRequest(http.MethodPost, v.URL+"/v1/embeddings", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+v.Key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("the fake's embeddings answer: %d %s %v", resp.StatusCode, answer, err)
	}
	return string(answer)
}

// The differential test of the decoder: an answer read from a batch line gives the vectors, the usage and the
// error Embed gives for the same answer, a 200 answer through the decoder and an error answer through the line
// reader, whose embedding rule makes a too long input context_length as Embed does.
func TestEmbedDecodeMatchesSync(t *testing.T) {
	v, tg := batchVendor(t)
	tg.VendorModel = "e1"
	inputs := []string{"a", "bb", "ccc"}
	vec := `[0.5,0.25]`
	usage := `"usage":{"prompt_tokens":7,"total_tokens":7}`
	data := func(indexes ...int) string {
		var parts []string
		for _, i := range indexes {
			parts = append(parts, fmt.Sprintf(`{"object":"embedding","index":%d,"embedding":%s}`, i, vec))
		}
		return `"data":[` + strings.Join(parts, ",") + `]`
	}
	cases := []struct {
		name   string
		status int
		body   string
	}{
		{"the fake's answer", 200, fakeEmbedAnswer(t, v, inputs...)},
		{"not JSON", 200, `not json`},
		{"no data", 200, `{"data":[]}`},
		{"two vectors for three inputs", 200, `{` + data(0, 1) + `,` + usage + `}`},
		{"index 3 for three inputs", 200, `{` + data(0, 1, 3) + `,` + usage + `}`},
		{"index 0 twice", 200, `{` + data(0, 0, 1) + `,` + usage + `}`},
		{"four vectors for three inputs", 200, `{` + data(0, 1, 2, 3) + `,` + usage + `}`},
		{"an empty vector", 200, `{"data":[{"index":0,"embedding":[]},{"index":1,"embedding":[1]},{"index":2,"embedding":[1]}],` + usage + `}`},
		{"no usage", 200, `{` + data(2, 1, 0) + `}`},
		{"negative usage", 200, `{` + data(2, 1, 0) + `,"usage":{"prompt_tokens":-4}}`},
		{"maximum context length", 400, `{"error":{"message":"This model's maximum context length is 8192 tokens","type":"invalid_request_error"}}`},
		{"too long", 400, `{"error":{"message":"Input Is Too Long for this model","type":"invalid_request_error"}}`},
		{"413", 413, `{"error":{"message":"Request too large","type":"invalid_request_error"}}`},
		{"other bad request", 400, `{"error":{"message":"dimensions must be at most 3072","type":"invalid_request_error"}}`},
		{"rate limit", 429, `{"error":{"message":"Rate limit reached","type":"requests","code":"rate_limit_exceeded"}}`},
	}
	for _, c := range cases {
		v.Script(fakevendor.Reply{Status: c.status, Body: c.body})
		resp, syncErr := New(http.DefaultClient).Embed(context.Background(), tg, &core.EmbedRequest{Input: inputs})
		var r core.BatchResult
		if c.status == 200 {
			r = core.BatchResult{CustomID: "r0-1"}
			batchCodecs[core.TypeEmbedding].Decode(embedItem("r0-1", inputs...), []byte(c.body), &r)
		} else {
			var err error
			line := fmt.Sprintf(`{"id":"batch_req_1","custom_id":"r0-1","response":{"status_code":%d,"body":%s},"error":null}`, c.status, c.body)
			if r, err = resultLine(batchCodecs[core.TypeEmbedding], core.TypeEmbedding, []byte(line)); err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
		}

		var syncUsage core.Usage
		var syncVectors [][]float32
		if resp != nil {
			syncUsage = resp.Usage
			if syncErr == nil {
				syncVectors = resp.Vectors
			}
		}
		var vectors [][]float32
		if r.Embed != nil {
			vectors = r.Embed.Vectors
			if !reflect.DeepEqual(r.Embed.Usage, r.Usage) {
				t.Errorf("%s: the response's usage %+v is not the result's %+v", c.name, r.Embed.Usage, r.Usage)
			}
		}
		if !reflect.DeepEqual(vectors, syncVectors) {
			t.Errorf("%s: vectors %v, Embed gives %v", c.name, vectors, syncVectors)
		}
		if r.Usage.InputTokens != syncUsage.InputTokens || !bytes.Equal(r.Usage.Raw, syncUsage.Raw) {
			t.Errorf("%s: usage %+v %s, Embed gives %+v %s", c.name, r.Usage, r.Usage.Raw, syncUsage, syncUsage.Raw)
		}
		switch {
		case syncErr == nil:
			if r.Err != nil || r.Status != "succeeded" || r.Embed == nil {
				t.Errorf("%s: result %+v err %+v, Embed succeeds", c.name, r, r.Err)
			}
		default:
			want := vendorError(t, syncErr)
			if r.Err == nil || r.Status != "errored" || r.Embed != nil {
				t.Errorf("%s: result %+v, Embed fails with %+v", c.name, r, want)
				continue
			}
			if r.Err.Kind != want.Kind || r.Err.Message != want.Message || r.Err.HTTPStatus != want.HTTPStatus {
				t.Errorf("%s: error %+v, Embed gives %+v", c.name, r.Err, want)
			}
		}
	}
}

// The encoder table's embeddings entry goes to /v1/embeddings, and reads a results line up to Embed's cap; chat
// keeps the 32 MiB cap.
func TestEmbedLineURL(t *testing.T) {
	c, ok := batchCodecs[core.TypeEmbedding]
	if !ok || c.URL != "/v1/embeddings" || c.Encode == nil || c.Decode == nil || c.Item == nil || c.Error == nil || c.MaxLine != maxEmbedAnswer {
		t.Fatalf("the embeddings entry is %+v (held %v)", c, ok)
	}
	if c := batchCodecs[core.TypeChat]; c.MaxLine != 0 {
		t.Fatalf("the chat entry reads lines of %d bytes", c.MaxLine)
	}
}

// The OpenAI batch adapter offers chat and embedding rows.
func TestTypesHoldEmbedding(t *testing.T) {
	if got := NewBatch(nil).Types(); !slices.Contains(got, core.TypeChat) || !slices.Contains(got, core.TypeEmbedding) {
		t.Fatalf("Types = %v", got)
	}
}

// uploadedLines are the lines of the JSONL file of the fake's first upload.
func uploadedLines(t *testing.T, v *fakevendor.Vendor) []map[string]any {
	t.Helper()
	up := v.Requests()[0]
	_, params, err := mime.ParseMediaType(up.Header.Get("Content-Type"))
	if err != nil || up.Path != "/v1/files" {
		t.Fatalf("the first request is %s %s: %v", up.Method, up.Path, err)
	}
	mr := multipart.NewReader(bytes.NewReader(up.Body), params["boundary"])
	for {
		p, err := mr.NextPart()
		if err != nil {
			t.Fatalf("the upload holds no file: %v", err)
		}
		if p.FormName() != "file" {
			continue
		}
		content, _ := io.ReadAll(p)
		var out []map[string]any
		for _, line := range bytes.Split(bytes.TrimSpace(content), []byte("\n")) {
			out = append(out, jsonMap(t, line))
		}
		return out
	}
}

// waitEnded polls Status until the vendor batch has ended.
func waitEnded(t *testing.T, b *Batch, tg core.Target, ref core.VendorBatchRef) {
	t.Helper()
	for range 20 {
		st, err := b.Status(context.Background(), tg, ref)
		if err != nil {
			t.Fatal(err)
		}
		if st.State == "ended" {
			return
		}
	}
	t.Fatal("the vendor batch did not end")
}

// Three embedding rows go to the fake as one batch at /v1/embeddings and come back, each with one vector of the
// fake's dimension per input, placed by index, and the vendor's usage.
func TestEmbedBatchAgainstFake(t *testing.T) {
	v, tg := batchVendor(t)
	tg.VendorModel = "e1"
	b := NewBatch(http.DefaultClient)
	items := []core.BatchItem{embedItem("r0-1", "How to reset a password"), embedItem("r1-1", "a", "bb"), embedItem("r2-1", "x", "yy", "zzz")}
	ref, err := b.Submit(context.Background(), tg, batchLimits, "chunk-e", items)
	if err != nil {
		t.Fatal(err)
	}
	waitEnded(t, b, tg, ref)
	got := byID(results(t, b, tg, ref))
	if len(got) != 3 {
		t.Fatalf("%d results", len(got))
	}
	for _, it := range items {
		r := got[it.CustomID]
		if r.Status != "succeeded" || r.Err != nil || r.Embed == nil || len(r.Embed.Vectors) != len(it.Embed.Input) || r.Usage.InputTokens <= 0 {
			t.Fatalf("%s: result %+v err %+v", it.CustomID, r, r.Err)
		}
		for i, vec := range r.Embed.Vectors {
			if len(vec) != 4 || vec[0] != float32(i+1)/2 || vec[3] != float32(i+1)/5 {
				t.Fatalf("%s: vector %d = %v", it.CustomID, i, vec)
			}
		}
	}

	rec := v.Batches()[0]
	if rec.Endpoint != "/v1/embeddings" || !slices.Equal(rec.CustomIDs, []string{"r0-1", "r1-1", "r2-1"}) {
		t.Fatalf("record %+v", rec)
	}
	lines := uploadedLines(t, v)
	if len(lines) != 3 {
		t.Fatalf("%d uploaded lines", len(lines))
	}
	for i, l := range lines {
		want, _ := encodeEmbedLine(items[i], tg)
		body, _ := json.Marshal(l["body"])
		if l["custom_id"] != items[i].CustomID || l["method"] != "POST" || l["url"] != "/v1/embeddings" || len(l) != 4 ||
			!reflect.DeepEqual(jsonMap(t, body), jsonMap(t, want)) {
			t.Fatalf("line %d: %v", i, l)
		}
	}
	var create map[string]any
	if err := json.Unmarshal(v.Requests()[1].Body, &create); err != nil || create["endpoint"] != "/v1/embeddings" {
		t.Fatalf("create %s", v.Requests()[1].Body)
	}
}

// The count of vectors a batch answer must hold is the row's own: Results reads it from the batch's input file. An
// answer with too few vectors is errored as Embed errs, its usage kept; an input file the vendor no longer serves
// fails the read, so the next poll tries again.
func TestEmbedResultsCheckInputCount(t *testing.T) {
	v, tg := batchVendor(t)
	tg.VendorModel = "e1"
	b := NewBatch(http.DefaultClient)
	ref, err := b.Submit(context.Background(), tg, batchLimits, "chunk-c", []core.BatchItem{embedItem("r0-1", "a", "bb", "ccc")})
	if err != nil {
		t.Fatal(err)
	}
	waitEnded(t, b, tg, ref)
	obj, err := b.batch(context.Background(), tg, ref.ID)
	if err != nil || obj.OutputFileID == "" {
		t.Fatalf("batch %+v: %v", obj, err)
	}
	short := `{"custom_id":"r0-1","response":{"status_code":200,"body":{"data":[{"index":0,"embedding":[1]},{"index":1,"embedding":[1]}],` +
		`"usage":{"prompt_tokens":9}}},"error":null}`
	v.Script(fakevendor.Reply{Path: "/v1/files/" + obj.OutputFileID + "/content", Body: short})
	rs := results(t, b, tg, ref)
	if len(rs) != 1 || rs[0].Status != "errored" || rs[0].Embed != nil || rs[0].Usage.InputTokens != 9 || rs[0].Err == nil ||
		rs[0].Err.Kind != core.ErrBadOutput || rs[0].Err.Message != "the vendor's answer does not hold one vector for each of the 3 inputs" {
		t.Fatalf("results %+v", rs)
	}

	v.Script(fakevendor.Reply{Path: "/v1/files/" + ref.Files[0] + "/content", Status: 404, Body: `{"error":{"message":"No such File object"}}`})
	err = b.Results(context.Background(), tg, ref, func(core.BatchResult) error { t.Fatal("a result was read"); return nil })
	if ve := vendorError(t, err); ve.HTTPStatus != 404 {
		t.Fatalf("an input file gone: %+v", ve)
	}
}

// An embeddings answer is far larger than a chat one: one row of 1,200 inputs at 3,072 dimensions makes a results
// line of about 40 MB, over the 32 MiB a chat line may hold. It is read whole, as Embed reads it, so the batch's
// other rows and the usage the vendor billed are not held back by it. A line over its type's limit names the limit.
func TestEmbedResultsReadLargeLine(t *testing.T) {
	_, tg := batchVendor(t)
	tg.VendorModel = "e1"
	b := NewBatch(http.DefaultClient)
	big := embedItem("r0-1", slices.Repeat([]string{"How to reset a password"}, 1200)...)
	big.Embed.Dimensions = 3072
	ref, err := b.Submit(context.Background(), tg, batchLimits, "chunk-l", []core.BatchItem{big, embedItem("r1-1", "a")})
	if err != nil {
		t.Fatal(err)
	}
	waitEnded(t, b, tg, ref)
	got := byID(results(t, b, tg, ref))
	if r := got["r0-1"]; r.Status != "succeeded" || r.Embed == nil || len(r.Embed.Vectors) != 1200 || r.Usage.InputTokens <= 0 {
		t.Fatalf("the large row: status %s err %+v", r.Status, r.Err)
	}
	for i, vec := range got["r0-1"].Embed.Vectors {
		if len(vec) != 3072 || vec[0] != float32(i+1)/2 {
			t.Fatalf("vector %d has %d dimensions, first %v", i, len(vec), vec[0])
		}
	}
	if r := got["r1-1"]; r.Status != "succeeded" || r.Embed == nil || len(r.Embed.Vectors) != 1 {
		t.Fatalf("the small row: status %s err %+v", r.Status, r.Err)
	}

	_, err = readLine(bufio.NewReader(strings.NewReader(strings.Repeat("x", 2<<20)+"\n")), 1<<20)
	if ve := vendorError(t, err); ve.Kind != core.ErrBadOutput || ve.Message != "a line of the vendor's results file is larger than 1 MiB" {
		t.Fatalf("a line over 1 MiB: %+v", ve)
	}
}

// Only a 200 line, which is in the output file, is checked against its row's inputs. A batch with no output file
// is read without its input file, so an input file the vendor no longer serves does not hold back its expired rows.
func TestEmbedResultsWithNoOutputFile(t *testing.T) {
	v, tg := batchVendor(t)
	tg.VendorModel = "e1"
	b := NewBatch(http.DefaultClient)
	v.ScriptBatch(fakevendor.BatchScript{Expire: 2})
	ref, err := b.Submit(context.Background(), tg, batchLimits, "chunk-x", []core.BatchItem{embedItem("r0-1", "a"), embedItem("r1-1", "b", "c")})
	if err != nil {
		t.Fatal(err)
	}
	obj, err := b.batch(context.Background(), tg, ref.ID)
	if err != nil || obj.Status != "expired" || obj.OutputFileID != "" || obj.ErrorFileID == "" {
		t.Fatalf("batch %+v: %v", obj, err)
	}
	input := "/v1/files/" + ref.Files[0] + "/content"
	v.Script(fakevendor.Reply{Path: input, Status: 404, Body: `{"error":{"message":"No such File object"}}`})
	got := byID(results(t, b, tg, ref))
	for _, id := range []string{"r0-1", "r1-1"} {
		if r := got[id]; len(got) != 2 || r.Status != "expired" || r.Err == nil || r.Err.Kind != core.ErrExpired {
			t.Fatalf("%s: result %+v err %+v", id, r, r.Err)
		}
	}
	for _, req := range v.Requests() {
		if req.Path == input {
			t.Fatal("the input file was read for a batch with no output file")
		}
	}
}

// A vendor batch holds one operation type: chat and embedding rows together are refused before any request.
func TestEmbedBatchMixedTypesRefused(t *testing.T) {
	v, tg := batchVendor(t)
	b := NewBatch(http.DefaultClient)
	for _, items := range [][]core.BatchItem{{chatItem("r0-1"), embedItem("r1-1", "a")}, {embedItem("r0-1", "a"), chatItem("r1-1")}} {
		_, err := b.Submit(context.Background(), tg, batchLimits, "chunk-m", items)
		if ve := vendorError(t, err); ve.Kind != core.ErrBadRequest {
			t.Fatalf("mixed types: %+v", ve)
		}
	}
	if n := len(v.Requests()); n != 0 {
		t.Fatalf("a refused submit sent %d requests", n)
	}
}
