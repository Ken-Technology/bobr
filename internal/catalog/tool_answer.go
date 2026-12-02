// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"

	"github.com/Ken-Technology/bobr/internal/core"
)

// toolList is a ToolAnswer of a list: {"<key>": rows}, like the answers of the other list routes, with rows never
// null.
func toolList[T any](key string, rows []T, err error) ([]byte, error) {
	if err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []T{}
	}
	return json.Marshal(map[string][]T{key: rows})
}

// settingsSpec reads the spec of the settings object an answer holds. A settings object not yet written has the
// spec {}.
func settingsSpec(body []byte) (core.SettingsSpec, error) {
	var o core.Object
	if err := json.Unmarshal(body, &o); err != nil {
		return core.SettingsSpec{}, err
	}
	var spec core.SettingsSpec
	if len(o.Spec) > 0 {
		if err := json.Unmarshal(o.Spec, &spec); err != nil {
			return core.SettingsSpec{}, err
		}
	}
	return spec, nil
}
