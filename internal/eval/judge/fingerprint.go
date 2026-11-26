// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package judge

import (
	"encoding/json"
	"strconv"

	"github.com/Ken-Technology/bobr/internal/core"
)

// VerdictMAC is the verdict fingerprint: k.MAC(project, "verdict", the rubric version in decimal,
// the JSON of c.Input, c.Expected, the JSON of {"content": out.Content, "tool_calls": out.ToolCalls}).
// As in core.EvalKeys.OutputMAC, tool call ids and thinking signatures are blanked, since the vendor
// picks them anew on every call. A nil out, or one whose JSON fails, answers "".
func VerdictMAC(k core.EvalKeys, project string, rubricVersion int64, c core.Case, out *core.Response) string {
	if out == nil {
		return ""
	}
	input, err := json.Marshal(c.Input)
	if err != nil {
		return ""
	}
	var o struct {
		Content   []core.ContentPart `json:"content"`
		ToolCalls []core.ToolCall    `json:"tool_calls"`
	}
	for _, p := range out.Content {
		p.Signature = ""
		o.Content = append(o.Content, p)
	}
	for _, tc := range out.ToolCalls {
		tc.ID = ""
		o.ToolCalls = append(o.ToolCalls, tc)
	}
	output, err := json.Marshal(o)
	if err != nil {
		return ""
	}
	return k.MAC(project, []byte("verdict"), []byte(strconv.FormatInt(rubricVersion, 10)), input, []byte(c.Expected), output)
}
