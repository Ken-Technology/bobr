// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import "strings"

// MaxModelAliases is the most aliases one model takes.
const MaxModelAliases = 64

// MaxAliasBytes is the longest alias: 256, the most a call's model or X-Bobr-Pick takes, less the 8 bytes of
// "@minimal", the longest thinking level suffix, so every alias may take any level.
const MaxAliasBytes = 248

// ValidAlias reports whether s may be a model alias: 1 to MaxAliasBytes bytes of printable ASCII with no space,
// '@' or ','. '@' starts a thinking level suffix, and ',' separates names in a list.
func ValidAlias(s string) bool {
	if len(s) == 0 || len(s) > MaxAliasBytes {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; c <= ' ' || c > '~' || c == '@' || c == ',' {
			return false
		}
	}
	return true
}

// SplitModelRef splits a name a caller gives for a model into the name and the thinking level of its "@<level>"
// suffix; ThinkingUnset when it has none. A suffix that is not a level is ErrInvalid. A leading '@' is no suffix,
// since no name comes before it: the whole of s goes on as the name, which nothing holds.
func SplitModelRef(s string) (string, ThinkingLevel, error) {
	i := strings.LastIndexByte(s, '@')
	if i <= 0 {
		return s, ThinkingUnset, nil
	}
	if level := ThinkingLevel(s[i+1:]); onLadder(level) {
		return s[:i], level, nil
	}
	return "", ThinkingUnset, Errorf(ErrInvalid, "model %s: %q after @ is not a thinking level; one of none, minimal, low, medium, high, max",
		s[:i], s[i+1:])
}

// ValidModelRef reports whether s is a model name or an alias, with an optional "@<level>" suffix.
func ValidModelRef(s string) bool {
	name, _, err := SplitModelRef(s)
	return err == nil && (ValidName(name) || ValidAlias(name))
}

// IndexModelAliases builds ModelAliases from Models.
func (s *Snapshot) IndexModelAliases() { s.ModelAliases = modelAliasIndex(s.Models) }

// modelAliasIndex is each alias, lower-cased, to its model. An alias that is another model's name is left out, and
// one that two models list (a registry written before the store refused that) goes to the first model by name. A
// model may list its own name in another case, so a caller's spelling of it in that case finds it.
func modelAliasIndex(models map[string]ModelSpec) map[string]string {
	idx := map[string]string{}
	for _, name := range sortedKeys(models) {
		for _, a := range models[name].Aliases {
			k := strings.ToLower(a)
			if _, isModel := models[k]; isModel && k != name {
				continue
			}
			if _, taken := idx[k]; !taken {
				idx[k] = name
			}
		}
	}
	return idx
}

// ModelByName answers the model name stands for: a model or a family of that name, else the model that lists it
// as an alias, in any case, else the live model a model once called name was renamed to. ok is false when nothing
// does.
func (s *Snapshot) ModelByName(name string) (string, bool) {
	if _, ok := s.Models[name]; ok {
		return name, true
	}
	if _, ok := s.Families[name]; ok {
		return name, true
	}
	idx := s.ModelAliases
	if idx == nil {
		idx = modelAliasIndex(s.Models)
	}
	if m, ok := idx[strings.ToLower(name)]; ok {
		return m, true
	}
	// A former name of a model that was renamed answers as the model, while that model lives.
	if cur, ok := s.FormerNames.Current(KindModel, name); ok {
		if _, live := s.Models[cur]; live {
			return cur, true
		}
	}
	return "", false
}

// CanonicalModel is SplitModelRef, then ModelByName on the name: the model a caller's name stands for and the
// level its suffix sets. A name nothing holds comes back as it is, so the resolver answers that it is not
// registered. A suffix that is not a level is ErrInvalid only after a name something holds; after any other
// name, such as a dated id like "name@20240620", the '@' is part of the name and the whole of ref comes back, so
// an operation that sets the model still ignores it.
func (s *Snapshot) CanonicalModel(ref string) (string, ThinkingLevel, error) {
	name, level, err := SplitModelRef(ref)
	if err != nil {
		if _, ok := s.ModelByName(ref[:strings.LastIndexByte(ref, '@')]); ok {
			return "", ThinkingUnset, err
		}
		return ref, ThinkingUnset, nil
	}
	if m, ok := s.ModelByName(name); ok {
		return m, level, nil
	}
	return name, level, nil
}
