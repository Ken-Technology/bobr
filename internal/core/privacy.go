// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// tenancy: privacy routing. A requirement (PrivacyNeed) comes from the settings and from the call; a vendor or a
// route entry declares what it offers (VendorPrivacy); CheckPrivacy says whether the claims meet the requirement.

func init() {
	// These adapters merge Target.ExtraBody into the body they send and send Target.Headers. An adapter that
	// starts to do both declares itself here. deepgram sends Target.ExtraBody as query parameters, since Deepgram
	// takes its options in the query.
	DeclarePrivacyRequest("openai")
	DeclarePrivacyRequest("anthropic")
	DeclarePrivacyRequest(AdapterMapped)
	DeclarePrivacyRequest("wire")
	DeclarePrivacyRequest("deepgram")
}

// regionNone is the region two requirements with no region in common narrow to. No vendor may declare it, so a
// call that requires it fails closed.
const regionNone = "none"

// maxRegionLabel is the most bytes of one region label.
const maxRegionLabel = 64

// privacyItems names the items of the header form, for error messages.
const privacyItems = "items are zdr, no-training and region=<label>"

// ValidRegion reports whether s is a region label: lowercase a-z and 0-9 in parts joined by single dashes, at
// most 64 bytes, such as eu or eu-west-1. A tenant key's regions are checked with it too.
func ValidRegion(s string) bool {
	if s == "" || len(s) > maxRegionLabel {
		return false
	}
	dash := true // a label starts with no dash
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
			dash = false
		case c == '-' && !dash:
			dash = true
		default:
			return false
		}
	}
	return !dash
}

// quoteItem is item quoted, when it is at most 64 bytes of printable ASCII; else "an item", so an error never
// repeats a long or binary value.
func quoteItem(item string) string {
	if len(item) > 64 || strings.ContainsFunc(item, func(r rune) bool { return r < 0x20 || r > 0x7e }) {
		return "an item"
	}
	return fmt.Sprintf("item %q", item)
}

// ParsePrivacy reads the header form. "" is nil, nil. An error wraps ErrInvalid and names the bad item.
func ParsePrivacy(s string) (*PrivacyNeed, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	// Count before splitting, so a long header with many commas is refused without building its items.
	if items := strings.Count(s, ",") + 1; items > MaxPrivacyItems {
		return nil, Errorf(ErrInvalid, "%s: %d items; at most %d", HeaderPrivacy, items, MaxPrivacyItems)
	}
	n := &PrivacyNeed{}
	for item := range strings.SplitSeq(s, ",") {
		item = strings.TrimSpace(item)
		label, isRegion := strings.CutPrefix(item, "region=")
		switch {
		case item == "":
			return nil, Errorf(ErrInvalid, "%s: an empty item; %s", HeaderPrivacy, privacyItems)
		case item == "zdr":
			n.ZDR = true
		case item == "no-training":
			n.NoTraining = true
		case isRegion && ValidRegion(label):
			n.Regions = append(n.Regions, label)
		case isRegion:
			return nil, Errorf(ErrInvalid, "%s: bad region in %s; a region is lowercase a-z, 0-9 and single dashes, at most %d bytes",
				HeaderPrivacy, quoteItem(item), maxRegionLabel)
		default:
			return nil, Errorf(ErrInvalid, "%s: unknown %s; %s", HeaderPrivacy, quoteItem(item), privacyItems)
		}
	}
	n.Regions = regionSet(n.Regions)
	if len(n.Regions) > MaxPrivacyRegions {
		return nil, Errorf(ErrInvalid, "%s: %d regions; at most %d", HeaderPrivacy, len(n.Regions), MaxPrivacyRegions)
	}
	return n, nil
}

// regionSet is regions sorted, without duplicates, in a new slice; nil when regions is empty.
func regionSet(regions []string) []string {
	if len(regions) == 0 {
		return nil
	}
	out := slices.Clone(regions)
	slices.Sort(out)
	return slices.Compact(out)
}

// String is the header form: zdr, no-training, then region=<label> sorted; "" for nil or empty.
func (n *PrivacyNeed) String() string {
	if n.Empty() {
		return ""
	}
	var items []string
	if n.ZDR {
		items = append(items, "zdr")
	}
	if n.NoTraining {
		items = append(items, "no-training")
	}
	for _, r := range regionSet(n.Regions) {
		items = append(items, "region="+r)
	}
	return strings.Join(items, ", ")
}

// Empty reports whether n requires nothing (nil included).
func (n *PrivacyNeed) Empty() bool {
	return n == nil || (!n.ZDR && !n.NoTraining && len(n.Regions) == 0)
}

// Narrow merges two requirements so the result is at least as strict as each. Never answers one of its inputs.
// The booleans OR. Two region lists keep each label of either that the other allows, sorted and without
// duplicates; nothing kept is [none], which no vendor meets, so the call fails closed instead of widening.
func Narrow(a, b *PrivacyNeed) *PrivacyNeed {
	if a.Empty() && b.Empty() {
		return nil
	}
	if a == nil {
		a = &PrivacyNeed{}
	}
	if b == nil {
		b = &PrivacyNeed{}
	}
	out := &PrivacyNeed{ZDR: a.ZDR || b.ZDR, NoTraining: a.NoTraining || b.NoTraining}
	switch {
	case len(a.Regions) == 0:
		out.Regions = regionSet(b.Regions)
	case len(b.Regions) == 0:
		out.Regions = regionSet(a.Regions)
	default:
		var keep []string
		for _, r := range a.Regions {
			if RegionAllowed(r, b.Regions) {
				keep = append(keep, r)
			}
		}
		for _, r := range b.Regions {
			if RegionAllowed(r, a.Regions) {
				keep = append(keep, r)
			}
		}
		if out.Regions = regionSet(keep); out.Regions == nil {
			out.Regions = []string{regionNone}
		}
	}
	return out
}

// RegionAllowed reports whether region is allowed: equal to a label of allowed, or starting with it and "-".
func RegionAllowed(region string, allowed []string) bool {
	for _, a := range allowed {
		if region == a || strings.HasPrefix(region, a+"-") {
			return true
		}
	}
	return false
}

// CheckPrivacy checks claims against need, for an entry whose vendor uses adapter. ok is false with a reason
// when they fall short; send is the claims' Request when a met item relies on a "request" claim, which counts
// only when SendsPrivacyRequest(adapter).
func CheckPrivacy(need *PrivacyNeed, claims *VendorPrivacy, adapter string) (send *SendExtra, reason string, ok bool) {
	if need.Empty() {
		return nil, "", true
	}
	var c VendorPrivacy
	if claims != nil {
		c = *claims
	}
	byRequest := false
	check := func(item string, wanted bool, level PrivacyLevel) string {
		switch {
		case !wanted || level == PrivacyAccount:
			return ""
		case level != PrivacyRequest:
			return item + ": not declared"
		case !SendsPrivacyRequest(adapter):
			return item + ": on request, but adapter " + adapter + " does not send request fields"
		case c.Request == nil || len(c.Request.Headers)+len(c.Request.Body) == 0:
			return item + ": on request, but no request fields are declared"
		}
		byRequest = true
		return ""
	}
	if r := check("zdr", need.ZDR, c.ZDR); r != "" {
		return nil, r, false
	}
	if r := check("no-training", need.NoTraining, c.NoTraining); r != "" {
		return nil, r, false
	}
	if len(need.Regions) > 0 {
		if len(c.Regions) == 0 {
			return nil, "region: none declared", false
		}
		for _, r := range c.Regions {
			if !RegionAllowed(r, need.Regions) {
				return nil, "region: " + r + " is not in " + strings.Join(need.Regions, " or "), false
			}
		}
	}
	if byRequest {
		return c.Request, "", true
	}
	return nil, "", true
}

// PrivacyUnmet is the refusal of a call no vendor meets. It wraps the VendorError the pipeline answers
// (kind privacy, code privacy_unmet) and carries the requirement in header form for the row.
type PrivacyUnmet struct {
	Need string
	Err  *VendorError
}

func (e *PrivacyUnmet) Error() string { return e.Err.Error() }

func (e *PrivacyUnmet) Unwrap() error { return e.Err }

// maxEvidenceBytes is the most bytes of a claim's evidence.
const maxEvidenceBytes = 1000

// reservedRequestHeader reports whether a request claim may not send header name: the key headers, the body's
// own headers and bobr's X-Bobr-* headers, compared without case.
func reservedRequestHeader(name string) bool {
	for _, h := range []string{"Authorization", "x-api-key", "Content-Type", "Content-Length", "Host"} {
		if strings.EqualFold(name, h) {
			return true
		}
	}
	return strings.HasPrefix(strings.ToLower(name), "x-bobr-")
}

// ValidatePrivacyNeed checks a requirement given as JSON, such as the native body's privacy, the way settings
// check theirs, each problem under "privacy". The requirement then travels in the header's form, so that form
// must read back: at most MaxPrivacyItems items, zdr and no-training counted. The error wraps ErrInvalid.
func ValidatePrivacyNeed(n *PrivacyNeed) error {
	var p problems
	if n != nil {
		validatePrivacyNeed(&p, "privacy", n)
		if _, err := ParsePrivacy(n.String()); len(p) == 0 && err != nil {
			p.add("privacy", "at most %d items in all, counting zdr, no_training and each region", MaxPrivacyItems)
		}
	}
	if len(p) > 0 {
		return Errorf(ErrInvalid, "%s", strings.Join(p, "; "))
	}
	return nil
}

// MsgPrivacyObject refuses a batch row's or line's privacy that DecodePrivacyObject does not read.
const MsgPrivacyObject = "privacy must be an object of zdr, no_training and regions, as a call's privacy"

// DecodePrivacyObject reads raw, the privacy of a native batch row or an OpenAI batch line, as a requirement: an
// object of zdr, no_training and regions. null, any other JSON value, an unknown field and a field that is null
// answer false, so a row that fills privacy from a template and leaves it unset is refused, not read as no
// requirement. It does not check the requirement: ValidatePrivacyNeed does.
func DecodePrivacyObject(raw []byte) (*PrivacyNeed, bool) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil { // null reads as a nil map
		return nil, false
	}
	for _, v := range fields {
		if string(v) == "null" {
			return nil, false
		}
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var n PrivacyNeed
	if dec.Decode(&n) != nil {
		return nil, false
	}
	return &n, true
}

// validateRegions checks a list of region labels: at most MaxPrivacyRegions, each a label and not none.
func validateRegions(p *problems, field string, regions []string) {
	if len(regions) > MaxPrivacyRegions {
		p.add(field, "at most %d regions, got %d", MaxPrivacyRegions, len(regions))
	}
	for _, r := range regions {
		switch {
		case !ValidRegion(r):
			p.add(field, "%q is not a region: lowercase a-z, 0-9 and single dashes, at most %d bytes", cutBytes(r, 64), maxRegionLabel)
		case r == regionNone || strings.HasPrefix(r, regionNone+"-"):
			// none-1 would match the requirement none by the prefix rule, so it is refused too.
			p.add(field, "%s is not a region: none is what two requirements with no region in common narrow to, "+
				"and no label may start with none-", r)
		}
	}
}

// cutBytes is s cut to its first n bytes, for a message that quotes it.
func cutBytes(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// plainValue reports whether s is at most limit bytes of valid UTF-8 with no control characters, tab allowed
// when tab is set.
func plainValue(s string, limit int, tab bool) bool {
	return len(s) <= limit && utf8.ValidString(s) &&
		!strings.ContainsFunc(s, func(r rune) bool { return (r < 0x20 && !(tab && r == '\t')) || r == 0x7f })
}
