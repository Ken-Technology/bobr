// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The limits of a catalog file.
const (
	maxFileBytes  = 32 << 20
	maxFileModels = 10000
	maxFileOffers = 100000
	maxIDBytes    = 256
	maxURLBytes   = 2048
	maxPlusDays   = 3650
)

func init() {
	registerSource("file", sourceKind{Public: false, New: func(s *Service, name string, spec core.CatalogSourceSpec, _ string) (core.SourceReader, error) {
		return &fileSource{s: s, name: name, location: spec.Location}, nil
	}})
}

// fileSource reads a person's catalog file under BOBR_CATALOG_DIR. The format is in docs/catalog-file.md.
type fileSource struct {
	s        *Service
	name     string
	location string
}

func (f *fileSource) Name() string { return f.name }

// Fetch reads the file. One whose SHA-256 is the last good run's ETag is not modified.
func (f *fileSource) Fetch(_ context.Context, prev core.SourceState) (core.SourceBatch, error) {
	data, err := f.read()
	if err != nil {
		return core.SourceBatch{}, err
	}
	raw := sha256.Sum256(data)
	sum := hex.EncodeToString(raw[:])
	where := "file:" + f.location
	if sum == prev.ETag {
		return core.SourceBatch{NotModified: true, ETag: sum, SHA256: sum, URL: where}, nil
	}
	b, err := parseCatalogFile(data, f.s.clock.Now().UTC())
	if err != nil {
		return core.SourceBatch{}, fmt.Errorf("catalog source %s: %s: %w", f.name, f.location, err)
	}
	b.ETag, b.SHA256, b.URL = sum, sum, where
	return b, nil
}

// read reads the file, only from inside BOBR_CATALOG_DIR: a path that leaves it, by .. or by a symlink, is refused.
func (f *fileSource) read() ([]byte, error) {
	dir := f.s.cfg.CatalogDir
	if dir == "" {
		return nil, core.Errorf(core.ErrInvalid, "BOBR_CATALOG_DIR is not set: a file source cannot run")
	}
	leaves := core.Errorf(core.ErrInvalid, "catalog source %s: %s leaves BOBR_CATALOG_DIR", f.name, f.location)
	loc := f.location
	if loc == "" {
		return nil, core.Errorf(core.ErrInvalid, "catalog source %s has no location", f.name)
	}
	if filepath.IsAbs(loc) || strings.Contains(loc, `\`) || slices.Contains(strings.Split(loc, "/"), "..") {
		return nil, leaves
	}
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, core.Errorf(core.ErrInvalid, "BOBR_CATALOG_DIR cannot be read: %v", pathErr(err))
	}
	path, err := filepath.EvalSymlinks(filepath.Join(root, filepath.FromSlash(loc)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, core.Errorf(core.ErrNotFound, "catalog source %s: %s does not exist in BOBR_CATALOG_DIR", f.name, f.location)
	}
	if err != nil {
		return nil, fmt.Errorf("catalog source %s: %s: %v", f.name, f.location, pathErr(err))
	}
	if rel, err := filepath.Rel(root, path); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, leaves
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("catalog source %s: %s: %v", f.name, f.location, pathErr(err))
	}
	defer file.Close()
	if st, err := file.Stat(); err != nil || !st.Mode().IsRegular() {
		return nil, core.Errorf(core.ErrInvalid, "catalog source %s: %s is not a file", f.name, f.location)
	}
	data, err := io.ReadAll(io.LimitReader(file, maxFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("catalog source %s: %s: %v", f.name, f.location, err)
	}
	if len(data) > maxFileBytes {
		return nil, core.Errorf(core.ErrInvalid, "catalog source %s: %s is larger than %d bytes", f.name, f.location, maxFileBytes)
	}
	return data, nil
}

// pathErr is a file error without its path, which names the server's folders.
func pathErr(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

// The catalog file format.
type catalogFile struct {
	Version   int         `yaml:"version"`
	SourceURL string      `yaml:"source_url"`
	AsOf      string      `yaml:"as_of"`
	Models    []fileModel `yaml:"models"`
}

type fileModel struct {
	ID               string      `yaml:"id"`
	Family           string      `yaml:"family"`
	ReleaseDate      string      `yaml:"release_date"`
	Status           string      `yaml:"status"`
	KnowledgeCutoff  string      `yaml:"knowledge_cutoff"`
	OpenWeights      bool        `yaml:"open_weights"`
	InputModalities  []string    `yaml:"input_modalities"`
	OutputModalities []string    `yaml:"output_modalities"`
	ContextWindow    int         `yaml:"context_window"`
	MaxOutput        int         `yaml:"max_output"`
	Offers           []fileOffer `yaml:"offers"`
}

type fileOffer struct {
	Provider      string           `yaml:"provider"`
	ID            string           `yaml:"id"`
	Price         filePrice        `yaml:"price"`
	Capabilities  fileCapabilities `yaml:"capabilities"`
	ContextWindow int              `yaml:"context_window"`
	MaxOutput     int              `yaml:"max_output"`
	Status        string           `yaml:"status"`
	DeprecatedAt  string           `yaml:"deprecated_at"`
	RetiresAt     string           `yaml:"retires_at"`
	Successor     string           `yaml:"successor"`
}

type filePrice struct {
	Input          float64 `yaml:"input"`
	Output         float64 `yaml:"output"`
	CacheRead      float64 `yaml:"cache_read"`
	CacheWrite     float64 `yaml:"cache_write"`
	CacheWriteLong float64 `yaml:"cache_write_long"`
	Reasoning      float64 `yaml:"reasoning"`
}

type fileCapabilities struct {
	ThinkingLevels []string `yaml:"thinking_levels"`
	Tools          bool     `yaml:"tools"`
	JSONSchema     bool     `yaml:"json_schema"`
	Streaming      bool     `yaml:"streaming"`
}

// fileProblems collects what is wrong with a catalog file, each "<path>: <what>".
type fileProblems []string

func (p *fileProblems) add(path, format string, args ...any) {
	if len(*p) < 20 {
		*p = append(*p, path+": "+fmt.Sprintf(format, args...))
	}
}

// plainID reports whether s is 1 to 256 bytes of valid UTF-8 with no space or control character.
func plainID(s string) bool {
	if s == "" || len(s) > maxIDBytes || !utf8.ValidString(s) {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r == 0x7f })
}

// modelStatuses are the statuses a model or an offer may have.
var modelStatuses = []string{"ga", "preview", "deprecated", "retired"}

// fileDate reads a date: YYYY-MM-DD, or +<n>d for n days after today (n from 0 to 3650).
func fileDate(p *fileProblems, path, s string, today time.Time) string {
	if s == "" {
		return ""
	}
	if n, ok := strings.CutPrefix(s, "+"); ok {
		if days, ok := strings.CutSuffix(n, "d"); ok {
			if d, err := strconv.Atoi(days); err == nil && d >= 0 && d <= maxPlusDays && strconv.Itoa(d) == days {
				return today.AddDate(0, 0, d).Format(time.DateOnly)
			}
		}
		p.add(path, "must be YYYY-MM-DD or +<n>d with n from 0 to %d, got %q", maxPlusDays, s)
		return ""
	}
	if _, err := time.Parse(time.DateOnly, s); err != nil {
		p.add(path, "must be YYYY-MM-DD or +<n>d, got %q", s)
		return ""
	}
	return s
}

// checkPrice adds a problem for each price that is not a finite number of at least 0.
func checkPrice(p *fileProblems, path string, pr filePrice) {
	for _, f := range []struct {
		name string
		v    float64
	}{{"input", pr.Input}, {"output", pr.Output}, {"cache_read", pr.CacheRead}, {"cache_write", pr.CacheWrite},
		{"cache_write_long", pr.CacheWriteLong}, {"reasoning", pr.Reasoning}} {
		if math.IsNaN(f.v) || math.IsInf(f.v, 0) {
			p.add(path+"."+f.name, "must be a finite number")
		} else if f.v < 0 {
			p.add(path+"."+f.name, "must be >= 0")
		}
	}
}

// checkModalities adds a problem for each modality that is not a short lowercase word.
func checkModalities(p *fileProblems, path string, mods []string) {
	for i, m := range mods {
		if m == "" || len(m) > 32 || strings.ContainsFunc(m, func(r rune) bool { return (r < 'a' || r > 'z') && r != '_' }) {
			p.add(fmt.Sprintf("%s[%d]", path, i), "must be a modality such as text or image, got %q", m)
		}
	}
}

// parseCatalogFile decodes a catalog file strictly and translates it into a batch. Any problem refuses the
// whole file, naming the field. today is the run's UTC date, for +<n>d dates and the default as_of.
func parseCatalogFile(data []byte, today time.Time) (core.SourceBatch, error) {
	var file catalogFile
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&file); err != nil {
		if errors.Is(err, io.EOF) {
			return core.SourceBatch{}, core.Errorf(core.ErrInvalid, "the file is empty")
		}
		return core.SourceBatch{}, decodeError(data, err)
	}
	var p fileProblems
	if file.Version != 1 {
		p.add("version", "must be 1, got %d", file.Version)
	}
	if file.SourceURL != "" {
		if u, err := url.Parse(file.SourceURL); err != nil || len(file.SourceURL) > maxURLBytes || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			p.add("source_url", "must be an http or https URL of at most %d bytes", maxURLBytes)
		}
	}
	asOf := fileDate(&p, "as_of", file.AsOf, today)
	if asOf == "" {
		asOf = today.Format(time.DateOnly)
	}
	if len(file.Models) > maxFileModels {
		p.add("models", "has %d models; at most %d", len(file.Models), maxFileModels)
		return core.SourceBatch{}, core.Errorf(core.ErrInvalid, "%s", strings.Join(p, "; "))
	}
	offerCount := 0
	for _, m := range file.Models {
		offerCount += len(m.Offers)
	}
	if offerCount > maxFileOffers {
		p.add("models", "has %d offers; at most %d", offerCount, maxFileOffers)
		return core.SourceBatch{}, core.Errorf(core.ErrInvalid, "%s", strings.Join(p, "; "))
	}

	var b core.SourceBatch
	seenModel, seenOffer := map[string]bool{}, map[string]bool{}
	for i, fm := range file.Models {
		at := fmt.Sprintf("models[%d]", i)
		if !core.ValidIdentity(fm.ID) {
			p.add(at+".id", "must be an identity <lab>/<model>, got %q", fm.ID)
		} else if seenModel[fm.ID] {
			p.add(at+".id", "%s is listed twice", fm.ID)
		}
		seenModel[fm.ID] = true
		if fm.Family != "" && !core.ValidIdentity(fm.Family) {
			p.add(at+".family", "must be a family <lab>/<line>, got %q", fm.Family)
		}
		status := cmp.Or(fm.Status, "ga")
		if !slices.Contains(modelStatuses, status) {
			p.add(at+".status", "must be ga, preview, deprecated or retired, got %q", fm.Status)
		}
		if c := fm.KnowledgeCutoff; c != "" {
			_, errMonth := time.Parse("2006-01", c)
			_, errDay := time.Parse(time.DateOnly, c)
			if errMonth != nil && errDay != nil {
				p.add(at+".knowledge_cutoff", "must be YYYY-MM or YYYY-MM-DD, got %q", c)
			}
		}
		checkModalities(&p, at+".input_modalities", fm.InputModalities)
		checkModalities(&p, at+".output_modalities", fm.OutputModalities)
		if fm.ContextWindow < 0 {
			p.add(at+".context_window", "must be >= 0")
		}
		if fm.MaxOutput < 0 {
			p.add(at+".max_output", "must be >= 0")
		}
		lab, name, _ := strings.Cut(fm.ID, "/")
		b.Models = append(b.Models, core.CatalogModel{ID: fm.ID, Lab: lab, Name: name, Family: fm.Family,
			ReleaseDate: fileDate(&p, at+".release_date", fm.ReleaseDate, today), KnowledgeCutoff: fm.KnowledgeCutoff,
			Status: status, OpenWeights: fm.OpenWeights, InputModalities: fm.InputModalities, OutputModalities: fm.OutputModalities,
			ContextWindow: fm.ContextWindow, MaxOutput: fm.MaxOutput, Source: "file"})

		for j, fo := range fm.Offers {
			oat := fmt.Sprintf("%s.offers[%d]", at, j)
			if !core.ValidName(fo.Provider) {
				p.add(oat+".provider", "must be a provider name, got %q", fo.Provider)
			}
			if !plainID(fo.ID) {
				p.add(oat+".id", "must be 1 to %d bytes with no space or control character, got %q", maxIDBytes, fo.ID)
			} else if key := fo.Provider + "/" + fo.ID; seenOffer[key] {
				p.add(oat+".id", "%s is listed twice", key)
			} else {
				seenOffer[key] = true
			}
			checkPrice(&p, oat+".price", fo.Price)
			var levels []core.ThinkingLevel
			for k, l := range fo.Capabilities.ThinkingLevels {
				if !slices.Contains(core.ThinkingLadder, core.ThinkingLevel(l)) {
					p.add(fmt.Sprintf("%s.capabilities.thinking_levels[%d]", oat, k), "must be a thinking level, got %q", l)
				}
				levels = append(levels, core.ThinkingLevel(l))
			}
			if fo.ContextWindow < 0 {
				p.add(oat+".context_window", "must be >= 0")
			}
			if fo.MaxOutput < 0 {
				p.add(oat+".max_output", "must be >= 0")
			}
			if fo.Status != "" && !slices.Contains(modelStatuses, fo.Status) {
				p.add(oat+".status", "must be ga, preview, deprecated or retired, got %q", fo.Status)
			}
			if fo.Successor != "" && !core.ValidIdentity(fo.Successor) {
				p.add(oat+".successor", "must be an identity <lab>/<model>, got %q", fo.Successor)
			}
			window := cmp.Or(fo.ContextWindow, fm.ContextWindow)
			b.Offers = append(b.Offers, core.Offer{Provider: fo.Provider, ProviderModel: fo.ID, ModelID: fm.ID, LinkedBy: "file",
				Price: core.Price{Input: fo.Price.Input, Output: fo.Price.Output, CacheRead: fo.Price.CacheRead,
					CacheWrite: fo.Price.CacheWrite, CacheWriteLong: fo.Price.CacheWriteLong, Reasoning: fo.Price.Reasoning,
					SourceURL: file.SourceURL, AsOf: asOf},
				ContextWindow: window, MaxOutput: cmp.Or(fo.MaxOutput, fm.MaxOutput),
				Capabilities: core.Capabilities{ThinkingLevels: levels, Tools: fo.Capabilities.Tools,
					JSONSchema: fo.Capabilities.JSONSchema, Streaming: fo.Capabilities.Streaming, ContextWindow: window},
				Status: cmp.Or(fo.Status, status), DeprecatedAt: fileDate(&p, oat+".deprecated_at", fo.DeprecatedAt, today),
				RetiresAt: fileDate(&p, oat+".retires_at", fo.RetiresAt, today), Successor: fo.Successor})
		}
	}
	if len(p) > 0 {
		return core.SourceBatch{}, core.Errorf(core.ErrInvalid, "%s", strings.Join(p, "; "))
	}
	return b, nil
}

// yaml's per-field decode errors: "line 12: field colour not found in type modelcat.fileModel", or
// "line 5: cannot unmarshal !!str `x` into int".
var (
	yamlLine    = regexp.MustCompile(`(?s)^line (\d+): (.*)$`)
	yamlUnknown = regexp.MustCompile(`^field (\S+) not found in type \S+$`)
	yamlGoType  = regexp.MustCompile(` into (\[\]\S+|modelcat\.\w+)$`)
)

// decodeError names each field yaml could not decode by its path in the file, such as
// "models[0].colour: unknown field", in place of a line number and a Go type.
func decodeError(data []byte, err error) error {
	var te *yaml.TypeError
	if !errors.As(err, &te) {
		return core.Errorf(core.ErrInvalid, "%v", err)
	}
	var root yaml.Node
	_ = yaml.Unmarshal(data, &root) // it decoded once already, so it parses
	keys := map[int][]fileKey{}
	fileKeys(&root, "", keys)
	var p fileProblems
	for _, e := range te.Errors {
		m := yamlLine.FindStringSubmatch(e)
		if m == nil {
			p.add("file", "%s", e)
			continue
		}
		line, _ := strconv.Atoi(m[1])
		field, what := "", m[2]
		if u := yamlUnknown.FindStringSubmatch(what); u != nil {
			field, what = u[1], "unknown field"
		}
		what = yamlGoType.ReplaceAllStringFunc(what, func(t string) string {
			if strings.HasPrefix(t, " into []") {
				return " into a list"
			}
			return " into a mapping"
		})
		path := "line " + m[1]
		for _, k := range keys[line] {
			if field == "" || k.name == field {
				path = k.path
				break
			}
		}
		p.add(path, "%s", what)
	}
	return core.Errorf(core.ErrInvalid, "%s", strings.Join(p, "; "))
}

// fileKey is one mapping key of a catalog file and its path.
type fileKey struct{ name, path string }

// fileKeys adds every mapping key under n to keys, by the line it is on.
func fileKeys(n *yaml.Node, path string, keys map[int][]fileKey) {
	switch n.Kind {
	case yaml.DocumentNode:
		for _, c := range n.Content {
			fileKeys(c, path, keys)
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i]
			at := k.Value
			if path != "" {
				at = path + "." + k.Value
			}
			keys[k.Line] = append(keys[k.Line], fileKey{name: k.Value, path: at})
			fileKeys(n.Content[i+1], at, keys)
		}
	case yaml.SequenceNode:
		for i, c := range n.Content {
			fileKeys(c, fmt.Sprintf("%s[%d]", path, i), keys)
		}
	}
}
