// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package bridge

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// OCR serves an OCR request through the chat adapter ad, with the ocr/v1 template. It sends one chat request
// with the document or image part and asks for the pages as JSON, then checks the answer and returns its pages
// sorted by index. The usage is the chat usage, with the pages as units and the fact bridge = ocr/v1: the
// model's chat price bills the tokens, not the pages. A refused answer is bad_output and still carries that
// usage, so the attempt's row keeps the tokens the vendor billed and the route moves to its next vendor.
func OCR(ctx context.Context, ad core.Adapter, t core.Target, req *core.OCRRequest) (*core.OCRResponse, error) {
	creq, err := ocrRequest(t, req)
	if err != nil {
		return nil, err
	}
	resp, err := ad.Chat(ctx, t, creq)
	if err != nil {
		return usageOnly(resp), err // the chat adapter's own error (ErrUnsupported included) and usage, unchanged
	}
	if resp == nil {
		return nil, errors.New("the chat adapter returned no answer")
	}
	pages, problem := readOCRPages(resp, req.Pages)
	if problem != "" {
		return &core.OCRResponse{Model: resp.VendorModel, Usage: ocrUsage(resp.Usage, 0)}, badOutput(problem)
	}
	return &core.OCRResponse{Model: resp.VendorModel, Pages: pages, Usage: ocrUsage(resp.Usage, len(pages))}, nil
}

// usageOnly is an answer that holds only the usage of resp, or nil when there is no resp.
func usageOnly(resp *core.Response) *core.OCRResponse {
	if resp == nil {
		return nil
	}
	return &core.OCRResponse{Usage: ocrUsage(resp.Usage, 0)}
}

// ocrUsage is the chat usage u, kept as it is, with pages as its units and the fact bridge = OCRTemplate on a
// copy of its facts. UnitsCounted is left as the adapter set it: the pages are counted for the record, but the
// tokens are what is billed.
func ocrUsage(u core.Usage, pages int) core.Usage {
	facts := maps.Clone(u.Facts)
	if facts == nil {
		facts = map[string]string{}
	}
	facts[core.FactBridge] = OCRTemplate
	u.Facts = facts
	u.Units, u.UnitKind = float64(pages), core.UnitPage
	return u
}

// ocrAnswer is the answer the schema asks for. Pointers tell a missing key from a zero value.
type ocrAnswer struct {
	Pages []struct {
		Index    *int    `json:"index"`
		Markdown *string `json:"markdown"`
	} `json:"pages"`
}

// readOCRPages reads and checks the pages of a chat answer, sorted by index. asked is the request's page list,
// empty for all. problem is "" for a good answer, else why it is refused. It never quotes page text.
func readOCRPages(resp *core.Response, asked []int) (pages []core.OCRPage, problem string) {
	if resp.FinishReason == "length" {
		return nil, "the model's answer was cut at its token limit; ask for fewer pages per call"
	}
	text := answerText(resp.Content)
	if text == "" {
		return nil, "the model's answer has no text"
	}
	var answer ocrAnswer
	dec := json.NewDecoder(strings.NewReader(text))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&answer); err != nil {
		return nil, "the model's answer is not the pages JSON: " + err.Error()
	}
	if dec.Decode(&json.RawMessage{}) != io.EOF {
		return nil, "the model's answer has data after its JSON"
	}
	if len(answer.Pages) == 0 {
		return nil, "the model's answer has no pages"
	}
	if len(answer.Pages) > ocrMaxPages {
		return nil, fmt.Sprintf("the model's answer has more than %d pages", ocrMaxPages)
	}

	var want map[int]bool
	if len(asked) > 0 {
		want = make(map[int]bool, len(asked))
		for _, p := range asked {
			want[p] = true
		}
	}
	seen := make(map[int]bool, len(answer.Pages))
	pages = make([]core.OCRPage, 0, len(answer.Pages))
	for i, p := range answer.Pages {
		switch {
		case p.Index == nil:
			return nil, fmt.Sprintf("page %d has no index", i)
		case p.Markdown == nil:
			return nil, fmt.Sprintf("page %d has no markdown", i)
		case *p.Index < 0:
			return nil, fmt.Sprintf("page index %d is below 0", *p.Index)
		case seen[*p.Index]:
			return nil, fmt.Sprintf("page index %d appears twice", *p.Index)
		case want != nil && !want[*p.Index]:
			return nil, fmt.Sprintf("page index %d was not asked for", *p.Index)
		}
		seen[*p.Index] = true
		// The bridge has no page images to return (include_image_base64 is ignored) and no dimensions.
		pages = append(pages, core.OCRPage{Index: *p.Index, Markdown: *p.Markdown, Images: json.RawMessage("[]")})
	}
	slices.SortFunc(pages, func(a, b core.OCRPage) int { return cmp.Compare(a.Index, b.Index) })
	return pages, ""
}
