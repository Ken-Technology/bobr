// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The observability workstream's reference rules: an alert names channels the settings have, and a secret an
// exporter or a channel names is not deleted.

// settingsKey is the project's settings object.
var settingsKey = objKey{core.KindSettings, "project"}

// observabilityOf decodes the settings object of objs; nil when there is none or it does not decode.
func observabilityOf(objs map[objKey]json.RawMessage) *core.ObservabilitySettings {
	spec, ok := objs[settingsKey]
	if !ok {
		return nil
	}
	var s struct {
		Observability *core.ObservabilitySettings `json:"observability"`
	}
	if json.Unmarshal(spec, &s) != nil {
		return nil
	}
	return s.Observability
}

// channelRule reports each alert whose notify names a channel missing from observability.channels of the
// project's settings. The problem points at the settings object, so a settings write that removes a channel
// an alert names is refused too.
func channelRule(objs map[objKey]json.RawMessage) []refProblem {
	var channels map[string]core.ChannelSpec
	if o := observabilityOf(objs); o != nil {
		channels = o.Channels
	}
	var out []refProblem
	for k, spec := range objs {
		if k.Kind != core.KindAlert {
			continue
		}
		decoded, err := core.DecodeSpec(k.Kind, spec)
		if err != nil {
			continue
		}
		for _, channel := range decoded.(*core.AlertSpec).Notify {
			if _, ok := channels[channel]; !ok {
				out = append(out, refProblem{From: k, To: settingsKey,
					Text: fmt.Sprintf("alert %s names channel %s, which does not exist in the settings", k.Name, channel)})
			}
		}
	}
	return out
}

// secretRefsRule answers each exporter's headers_ref and each channel's url_ref or secret_ref that names secret,
// exporters first, each by name. It reads only those fields from the JSON, so a settings object that does not
// decode still counts.
func secretRefsRule(objs map[objKey]json.RawMessage, secret string) []string {
	spec, ok := objs[settingsKey]
	if !ok {
		return nil
	}
	var s struct {
		Observability struct {
			Exporters map[string]struct {
				HeadersRef string `json:"headers_ref"`
			} `json:"exporters"`
			Channels map[string]struct {
				URLRef    string `json:"url_ref"`
				SecretRef string `json:"secret_ref"`
			} `json:"channels"`
		} `json:"observability"`
	}
	_ = json.Unmarshal(spec, &s) // a field of the wrong type is skipped; the rest is still read
	var users []string
	use := func(field, value string) {
		if value != "" && value == secret {
			users = append(users, fmt.Sprintf("%s (observability.%s)", settingsKey, field))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s.Observability.Exporters)) {
		use("exporters."+name+".headers_ref", s.Observability.Exporters[name].HeadersRef)
	}
	for _, name := range slices.Sorted(maps.Keys(s.Observability.Channels)) {
		c := s.Observability.Channels[name]
		use("channels."+name+".url_ref", c.URLRef)
		use("channels."+name+".secret_ref", c.SecretRef)
	}
	return users
}
