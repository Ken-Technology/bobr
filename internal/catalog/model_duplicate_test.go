// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"testing"
)

func TestModelDuplicateCommand(t *testing.T) {
	c, rest, ok := Find([]string{"model", "duplicate"})
	if !ok || len(rest) != 0 || !c.Write || ToolName(c) != "model_duplicate" || c.Usage() != "model duplicate <name>" {
		t.Fatalf("model duplicate: ok %v, write %v, tool %s, usage %q", ok, c.Write, ToolName(c), c.Usage())
	}
	req, err := c.Prepare(Values{"name": "small-1", "to": "large-1", "catalog": "acme/large-1",
		"vendor-model": []string{"fake-a=a-large-1", " fake-b = b-large-1 "}, "reason": "demo"})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(req.Body)
	if req.Method != "POST" || req.Path != "/admin/v1/models/small-1/duplicate" ||
		string(body) != `{"catalog":"acme/large-1","to":"large-1","vendor_models":{"fake-a":"a-large-1","fake-b":"b-large-1"}}` {
		t.Fatalf("request %s %s %s", req.Method, req.Path, body)
	}
	req, err = c.Prepare(Values{"name": "small-1", "to": "large-1", "reason": "demo"})
	if body, _ := json.Marshal(req.Body); err != nil || string(body) != `{"to":"large-1"}` {
		t.Fatalf("minimal: %s %v", body, err)
	}
	if _, err := c.Prepare(Values{"name": "small-1", "to": "large-1", "vendor-model": []string{"fake-a"}, "reason": "demo"}); err == nil ||
		err.Error() != `--vendor-model "fake-a": want vendor=id` {
		t.Fatalf("bad --vendor-model: %v", err)
	}
	if _, err := c.Prepare(Values{"name": "small-1", "reason": "demo"}); err == nil || err.Error() != "--to is required" {
		t.Fatalf("no --to: %v", err)
	}
}
