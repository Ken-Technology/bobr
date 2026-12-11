// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package mapped

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"

	"cel.dev/cel-go/cel"
	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/ext"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/Ken-Technology/bobr/internal/core"
)

// env is built once. It declares req and resp as map(string, dyn) and model as string, and adds only CEL's
// standard library, ext.Strings() and the two-variable comprehensions transformList, transformMap and
// transformMapEntry (a map whose keys are computed): no function that reads the network, a file or the clock.
var env = sync.OnceValues(func() (*cel.Env, error) {
	return cel.NewEnv(
		cel.Variable("req", cel.MapType(cel.StringType, cel.DynType)),
		cel.Variable("resp", cel.MapType(cel.StringType, cel.DynType)),
		cel.Variable("model", cel.StringType),
		ext.Strings(),
		ext.TwoVarComprehensions(),
	)
})

// costLimit is the most CEL cost one evaluation may spend.
const costLimit = 1_000_000

// maxCached is the most compiled mappings the cache holds. At the bound it is cleared before a new entry is added.
const maxCached = 1000

// programs holds one mapping's compiled expressions; usage, error and refuse are nil when the mapping has none.
type programs struct{ request, response, usage, error, refuse cel.Program }

// cache holds compiled mappings by the SHA-256 of the mapping's JSON. A changed mapping has another key, so a
// vendor edit never serves an old program.
var cache = struct {
	sync.Mutex
	m map[[32]byte]*programs
}{m: map[[32]byte]*programs{}}

// fieldError is a failure in one field of a mapping: request, response, usage, error, refuse or path.
type fieldError struct {
	field string
	err   error
}

func (e fieldError) Error() string { return e.field + ": " + e.err.Error() }

// fieldErrors is every field of a mapping that failed to compile.
type fieldErrors []fieldError

func (e fieldErrors) Error() string {
	s := make([]string, len(e))
	for i, f := range e {
		s[i] = f.Error()
	}
	return strings.Join(s, "; ")
}

// compile checks one expression and builds its program. field is "request", "response", "usage", "error" or
// "refuse": the first three must give a map, error and refuse a string (dyn passes both, and the value is checked
// when it runs).
func compile(field, expr string) (cel.Program, error) {
	if len(expr) > core.MaxExpressionBytes {
		return nil, errors.New("must be at most 16 KiB")
	}
	e, err := env()
	if err != nil {
		return nil, err
	}
	ast, iss := e.Compile(expr)
	if iss.Err() != nil {
		return nil, iss.Err()
	}
	want, ok := types.MapKind, false
	if field == "error" || field == "refuse" {
		want = types.StringKind
	}
	switch k := ast.OutputType().Kind(); k {
	case want, types.DynKind, types.AnyKind:
		ok = true
	}
	if !ok {
		name := "map"
		if want == types.StringKind {
			name = "string"
		}
		return nil, fmt.Errorf("must give a %s, gives %s", name, ast.OutputType())
	}
	return e.Program(ast, cel.CostLimit(costLimit), cel.InterruptCheckFrequency(100))
}

// compileMapping compiles m's expressions, or takes them from the cache. Its error is a fieldErrors naming each
// field that failed.
func compileMapping(m core.Mapping) (*programs, error) {
	raw, _ := json.Marshal(m)
	key := sha256.Sum256(raw)
	cache.Lock()
	p := cache.m[key]
	cache.Unlock()
	if p != nil {
		return p, nil
	}

	p = &programs{}
	var errs fieldErrors
	for _, f := range []struct {
		name string
		expr string
		to   *cel.Program
	}{
		{"request", m.Request, &p.request}, {"response", m.Response, &p.response}, {"usage", m.Usage, &p.usage},
		{"error", m.Error, &p.error}, {"refuse", m.Refuse, &p.refuse},
	} {
		if f.expr == "" {
			if f.name == "request" || f.name == "response" {
				errs = append(errs, fieldError{f.name, errors.New("is required")})
			}
			continue
		}
		prg, err := compile(f.name, f.expr)
		if err != nil {
			errs = append(errs, fieldError{f.name, err})
			continue
		}
		*f.to = prg
	}
	if len(errs) > 0 {
		return nil, errs
	}

	cache.Lock()
	defer cache.Unlock()
	if len(cache.m) >= maxCached {
		clear(cache.m)
	}
	cache.m[key] = p
	return p, nil
}

// eval runs one program and returns its result as plain JSON values: map[string]any, []any, float64, string, bool
// or nil. A cost-limit or deadline stop is an error, and so is a result JSON cannot hold.
func eval(ctx context.Context, p cel.Program, vars map[string]any) (any, error) {
	out, _, err := p.ContextEval(ctx, vars)
	if err != nil {
		return nil, err
	}
	native, err := out.ConvertToNative(reflect.TypeFor[*structpb.Value]())
	if err != nil {
		return nil, fmt.Errorf("the result is not JSON: %v", err)
	}
	pv, ok := native.(*structpb.Value)
	if !ok {
		return nil, errors.New("the result is not JSON")
	}
	raw, err := protojson.Marshal(pv)
	if err != nil {
		return nil, fmt.Errorf("the result is not JSON: %v", err)
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, fmt.Errorf("the result is not JSON: %v", err)
	}
	return v, nil
}

// jsonValue is v marshaled with encoding/json and read back as plain JSON values.
func jsonValue(v any) (any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out any
	err = json.Unmarshal(raw, &out)
	return out, err
}

// bodyValue is a vendor body as resp.body sees it: the JSON value when it is JSON, else its text.
func bodyValue(body []byte) any {
	if json.Valid(body) {
		var v any
		if json.Unmarshal(body, &v) == nil {
			return v
		}
	}
	return string(body)
}

// respVar is the resp variable: the status, the headers by lower-case name, and the body.
func respVar(status int, headers map[string]string, body []byte) map[string]any {
	h := make(map[string]any, len(headers))
	for k, v := range headers {
		h[strings.ToLower(k)] = v
	}
	return map[string]any{"status": int64(status), "headers": h, "body": bodyValue(body)}
}
