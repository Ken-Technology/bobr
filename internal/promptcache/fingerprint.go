// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"hash"
	"hash/crc32"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/Ken-Technology/bobr/internal/core"
)

const (
	MarkSpacing = 256 // bytes between marks before any doubling
	MaxMarks    = 512 // marks a fingerprint holds at most
)

const (
	maxHinted      = 16  // hinted parts whose ends are kept and that give a breakpoint
	maxPartEnds    = 384 // part-end marks a fingerprint holds at most
	longHintSecond = 300 // a hint above it asks for the vendor's longer lifetime
	// maxInlineParts is the inline data: bytes a request may carry and still get its component hashes:
	// computing them decodes the whole request again, which costs too much on the call path for large media.
	maxInlineParts = 1 << 20
)

// The keyed hashes start with these, so a mark and an affinity hash never equal another hash of the same secret.
var (
	markPrefix     = []byte("bobr-prefix-v1\x00")
	affinityPrefix = []byte("bobr-affinity-v1\x00")
)

// KeyedFingerprinter is the fingerprint step: it computes a request's fingerprint on the call path.
type KeyedFingerprinter struct {
	newMAC func() hash.Hash
	parts  func(rs *core.Resolved, req *core.Request) core.ComponentHashes
	clock  core.Clock
}

var _ Fingerprinter = (*KeyedFingerprinter)(nil)

// NewFingerprinter builds the step. newMAC is the cache keyer's NewMAC, parts its ComponentHashes.
func NewFingerprinter(newMAC func() hash.Hash, parts func(rs *core.Resolved, req *core.Request) core.ComponentHashes, clock core.Clock) *KeyedFingerprinter {
	return &KeyedFingerprinter{newMAC: newMAC, parts: parts, clock: clock}
}

// Fingerprint returns nil for a nil request or a call with no resolved config; never an error.
// It reads the request and keeps none of its text: only offsets, lengths and keyed hashes. Parts stays zero
// when the request carries more than 1 MiB of inline data: URIs (images, documents).
func (f *KeyedFingerprinter) Fingerprint(ctx context.Context, in core.PlanInput, req *core.Request) *core.Fingerprint {
	fp, inline := f.shape(in, req)
	if fp != nil && f.parts != nil && inline <= maxInlineParts {
		fp.Parts = f.parts(in.Resolved, req)
	}
	return fp
}

// shape is the fingerprint without its component hashes (Parts zero), and the bytes of the inline data: URIs
// the request carries. The record step calls it alone when it recomputes a fingerprint whose Parts it keeps.
func (f *KeyedFingerprinter) shape(in core.PlanInput, req *core.Request) (*core.Fingerprint, int) {
	if req == nil || in.Resolved == nil || f == nil || f.newMAC == nil {
		return nil, 0
	}
	rs := in.Resolved
	s := serialize(rs, req)
	defer s.release()
	fp := &core.Fingerprint{CallID: in.CallID, Project: in.Project, Operation: rs.Operation, Variant: rs.Variant,
		PromptBytes: s.total()}
	if f.clock != nil {
		fp.StartedAt = f.clock.Now()
	}
	fp.Marks = f.marks(s)
	at := func(part int) int { // the index of the mark at a part's end
		i, _ := slices.BinarySearchFunc(fp.Marks, s.ends[part], func(m core.Mark, off int) int { return cmp.Compare(m.Offset, off) })
		return i
	}
	fp.Signature = fp.Marks[at(s.signaturePart())].Hash
	for _, i := range s.hinted {
		ttl := core.CacheTTLShort
		if s.hints[i].TTLSeconds > longHintSecond {
			ttl = core.CacheTTLLong
		}
		fp.Breakpoints = append(fp.Breakpoints, core.Breakpoint{Mark: at(i), TTL: ttl})
	}
	if req.PromptCacheKey != "" {
		m := f.newMAC()
		m.Write(affinityPrefix)
		m.Write([]byte(req.PromptCacheKey))
		fp.Affinity = binary.BigEndian.Uint64(m.Sum(nil)[:8])
	}
	return fp, s.inline
}

// serialization is a request as the vendor reads it: the parts' bytes joined, each part's end offset and
// cache hint, and the indexes the marks need. data is a pooled buffer's: release gives it back.
type serialization struct {
	buf        *encodeBuffer
	data       []byte
	ends       []int
	hints      []*core.CacheHint
	lastTool   int   // -1 when no tool
	lastSystem int   // -1 when no system part
	hinted     []int // the first maxHinted parts with a hint, in order
	inline     int   // the bytes of the inline data: URIs, which the serialization holds as digests
}

// maxPooled is the largest buffer kept for the next call; a larger one is left to the garbage collector.
const maxPooled = 1 << 20

// encodeBuffer is a buffer and the JSON encoder that writes into it, kept together so both are reused.
type encodeBuffer struct {
	bytes.Buffer
	enc *json.Encoder
}

var buffers = sync.Pool{New: func() any {
	b := &encodeBuffer{}
	b.enc = json.NewEncoder(&b.Buffer)
	return b
}}

func (s *serialization) total() int { return len(s.data) }

// signaturePart is the part whose end gives the signature: the last system part, else the last tool, else the seed.
func (s *serialization) signaturePart() int {
	return max(s.lastSystem, s.lastTool, 0)
}

// release zeroes the bytes, so no prompt text stays in the pool, and gives the buffer back; s holds no bytes after it.
func (s *serialization) release() {
	clear(s.data)
	if s.buf != nil && s.buf.Cap() <= maxPooled {
		s.buf.Reset()
		buffers.Put(s.buf)
	}
	s.buf, s.data = nil, nil
}

// The JSON shapes of the parts. Every field is always written, so a part's bytes depend on its values alone.
type (
	seedPart struct {
		Model          string               `json:"model"`
		Thinking       core.ThinkingLevel   `json:"thinking"`
		ResponseFormat *core.ResponseFormat `json:"response_format"`
	}
	systemPart struct {
		Role string           `json:"role"`
		Part core.ContentPart `json:"part"`
	}
	contentPart struct {
		Role       core.Role        `json:"role"`
		ToolCallID string           `json:"tool_call_id"`
		IsError    bool             `json:"is_error"`
		Part       core.ContentPart `json:"part"`
	}
	toolCallPart struct {
		Role     core.Role     `json:"role"`
		ToolCall core.ToolCall `json:"tool_call"`
	}
	emptyMessagePart struct {
		Role       core.Role `json:"role"`
		ToolCallID string    `json:"tool_call_id"`
		IsError    bool      `json:"is_error"`
	}
)

// serialize lays out a request in the order a vendor reads it: the seed (model, thinking level, response
// format: a change there breaks the whole prefix), each tool, each system part, then each message's parts.
// Every cache hint is cleared from the bytes and kept beside its part, so a hint never changes the bytes.
// An inline data: image or document is written as its digest (see clean).
// The thinking level is the one sent: the registry's when it sets one, else the request's.
func serialize(rs *core.Resolved, req *core.Request) *serialization {
	buf := buffers.Get().(*encodeBuffer) // the bytes of json.Marshal, written into one buffer
	buf.Reset()
	enc := buf.enc
	s := &serialization{buf: buf, lastTool: -1, lastSystem: -1}
	add := func(v any, hint *core.CacheHint) int {
		start := buf.Len()
		if err := enc.Encode(v); err != nil {
			// The parts hold only strings, numbers, booleans and valid raw JSON, so this does not happen;
			// if it did, the part would read "null" for every call alike.
			buf.Truncate(start)
			buf.WriteString("null")
		} else {
			buf.Truncate(buf.Len() - 1) // Encode ends each value with a newline
		}
		s.ends = append(s.ends, buf.Len())
		s.hints = append(s.hints, hint)
		i := len(s.ends) - 1
		if hint != nil && len(s.hinted) < maxHinted {
			s.hinted = append(s.hinted, i)
		}
		return i
	}
	thinking := req.Thinking
	if rs.Settings.Thinking != core.ThinkingUnset {
		thinking = rs.Settings.Thinking
	}
	var rf *core.ResponseFormat
	if req.ResponseFormat != nil {
		c := *req.ResponseFormat
		c.Schema = validRaw(c.Schema)
		rf = &c
	}
	add(seedPart{Model: rs.ModelName, Thinking: thinking, ResponseFormat: rf}, nil)
	for _, t := range req.Tools {
		hint := t.Cache
		t.Cache, t.Schema = nil, validRaw(t.Schema)
		s.lastTool = add(t, hint)
	}
	for _, p := range req.System {
		hint := p.Cache
		s.lastSystem = add(systemPart{Role: string(core.RoleSystem), Part: s.clean(p)}, hint)
	}
	for _, m := range req.Messages {
		for _, p := range m.Content {
			add(contentPart{Role: m.Role, ToolCallID: m.ToolCallID, IsError: m.IsError, Part: s.clean(p)}, p.Cache)
		}
		for _, tc := range m.ToolCalls {
			tc.Arguments = validRaw(tc.Arguments)
			add(toolCallPart{Role: m.Role, ToolCall: tc}, nil)
		}
		if len(m.Content) == 0 && len(m.ToolCalls) == 0 {
			add(emptyMessagePart{Role: m.Role, ToolCallID: m.ToolCallID, IsError: m.IsError}, nil)
		}
	}
	s.data = buf.Bytes()
	return s
}

// clean is a content part without its cache hint, its raw form made valid JSON, and its inline data: image
// or document URL written as its digest (digestData): the same media gives the same bytes, so shared prefixes
// are kept, and a large one costs one fast pass instead of a JSON encode and a keyed hash of all its bytes.
func (s *serialization) clean(p core.ContentPart) core.ContentPart {
	p.Cache, p.Raw = nil, validRaw(p.Raw)
	p.ImageURL, p.DocumentURL = s.digestData(p.ImageURL), s.digestData(p.DocumentURL)
	return p
}

var fpCastagnoli = crc32.MakeTable(crc32.Castagnoli)

// digestData is a data: URI as "data:crc,<length>,<CRC-32C><CRC-32>" (hex), counting its bytes in s.inline; any
// other URL as it is. The digest only tells media apart, and the marks over it are keyed: two CRCs of different
// polynomials and the length make an accidental match about 2^-64 for a given pair. A cryptographic hash would
// be slower than the call path allows on a CPU without hash instructions (SHA-256: about 120 ms for 30 MiB);
// both CRCs run in hardware on amd64 and arm64.
func (s *serialization) digestData(uri string) string {
	if len(uri) < 5 || !strings.EqualFold(uri[:5], "data:") {
		return uri
	}
	s.inline += len(uri)
	var c, i uint32
	var chunk [32 << 10]byte // copied through a small buffer: a []byte of the whole URI would copy it at once
	for rest := uri; rest != ""; {
		n := copy(chunk[:], rest)
		c, i = crc32.Update(c, fpCastagnoli, chunk[:n]), crc32.Update(i, crc32.IEEETable, chunk[:n])
		rest = rest[n:]
	}
	var sum [8]byte
	binary.BigEndian.PutUint32(sum[:4], c)
	binary.BigEndian.PutUint32(sum[4:], i)
	return "data:crc," + strconv.Itoa(len(uri)) + "," + hex.EncodeToString(sum[:])
}

// validRaw is r when it is empty or valid JSON, else r as a JSON string, so encoding never fails on what a caller sent.
func validRaw(r json.RawMessage) json.RawMessage {
	if len(r) == 0 || json.Valid(r) {
		return r
	}
	b, _ := json.Marshal(string(r))
	return b
}

// marks picks the mark offsets and computes the running keyed hash at each, in one pass over the bytes.
//   - Required part ends: the seed's, the last tool's, the last system part's, each of the first 16 hinted
//     parts', and the last part's.
//   - Other part ends: all the others; when the two sets pass maxPartEnds, every k-th of the others.
//   - Interval marks: every multiple of the spacing below the prompt's length; the spacing starts at
//     MarkSpacing and doubles while all the distinct offsets pass MaxMarks.
func (f *KeyedFingerprinter) marks(s *serialization) []core.Mark {
	n, total := len(s.ends), s.total()
	required := map[int]bool{0: true, n - 1: true}
	for _, i := range append([]int{s.lastTool, s.lastSystem}, s.hinted...) {
		if i >= 0 {
			required[i] = true
		}
	}
	var others []int
	for i := range n {
		if !required[i] {
			others = append(others, i)
		}
	}
	ends := make(map[int]bool, len(required)+len(others)) // part-end offsets; every part has bytes, so they differ
	for i := range required {
		ends[s.ends[i]] = true
	}
	k := 1
	if len(required)+len(others) > maxPartEnds {
		room := maxPartEnds - len(required)
		k = (len(others) + room - 1) / room
	}
	for j, i := range others {
		if (j+1)%k == 0 {
			ends[s.ends[i]] = true
		}
	}

	spacing := MarkSpacing
	for {
		count := len(ends) + (total-1)/spacing
		for off := range ends {
			if off < total && off%spacing == 0 {
				count-- // an interval mark that is also a part end
			}
		}
		if count <= MaxMarks {
			break
		}
		spacing *= 2
	}

	marks := make([]core.Mark, 0, len(ends)+(total-1)/spacing)
	for off := range ends {
		marks = append(marks, core.Mark{Offset: off, PartEnd: true})
	}
	for off := spacing; off < total; off += spacing {
		if !ends[off] {
			marks = append(marks, core.Mark{Offset: off})
		}
	}
	slices.SortFunc(marks, func(a, b core.Mark) int { return cmp.Compare(a.Offset, b.Offset) })

	mac := f.newMAC()
	mac.Write(markPrefix)
	sum := make([]byte, 0, mac.Size())
	pos := 0
	for i := range marks {
		mac.Write(s.data[pos:marks[i].Offset])
		pos = marks[i].Offset
		sum = mac.Sum(sum[:0])
		marks[i].Hash = binary.BigEndian.Uint64(sum[:8])
	}
	return marks
}
