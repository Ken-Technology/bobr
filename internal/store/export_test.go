// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// What the store_test package tests of the unexported reference rules.
type (
	ObjKey     = objKey
	RefProblem = refProblem
)

var RefProblems = refProblems

// StillListed is stillListed, the pick lists' own "still used" check.
var StillListed = stillListed

// RefRuleNames names the rules of refRules in order, by their function names without the package.
func RefRuleNames() []string {
	names := make([]string, len(refRules))
	for i, rule := range refRules {
		name := runtime.FuncForPC(reflect.ValueOf(rule).Pointer()).Name()
		names[i] = name[strings.LastIndex(name, ".")+1:]
	}
	return names
}

// AddModelNameKind appends kind to modelNameKinds until t ends. The test must not run in parallel.
func AddModelNameKind(t testing.TB, kind core.Kind) {
	old := modelNameKinds
	modelNameKinds = append(slices.Clone(old), kind)
	t.Cleanup(func() { modelNameKinds = old })
}

// AddSecretUseRule appends rule to secretUseRules until t ends. The test must not run in parallel.
func AddSecretUseRule(t testing.TB, rule func(objs map[ObjKey]json.RawMessage, secret string) []string) {
	old := secretUseRules
	secretUseRules = append(slices.Clone(old), rule)
	t.Cleanup(func() { secretUseRules = old })
}

// SetTargetScorePage sets how many scores a page of ListTargetScorePage holds, until t ends. The test must not
// run in parallel.
func SetTargetScorePage(t testing.TB, n int) {
	old := targetScorePage
	targetScorePage = n
	t.Cleanup(func() { targetScorePage = old })
}

// SetPreviewCaps sets the statement timeout of a preview and of a ledger sum, and the preview's row cap,
// until t ends. The test must not run in parallel.
func SetPreviewCaps(t testing.TB, timeout time.Duration, maxRows int) {
	oldTimeout, oldRows := previewTimeout, previewMaxRows
	previewTimeout, previewMaxRows = timeout, maxRows
	t.Cleanup(func() { previewTimeout, previewMaxRows = oldTimeout, oldRows })
}

// RequeueStaleRowsQuery is the statement RequeueStaleRows runs, with its arguments.
var RequeueStaleRowsQuery = requeueStaleRows

// LockProjectForTest takes the change lock of project in tx, as a registry write or a trace deletion does, until tx
// ends.
func LockProjectForTest(ctx context.Context, tx pgx.Tx, project string) error {
	return lockProjectWrites(ctx, tx, project)
}

// LockTracesForTest takes the capture locks of traceIDs of project in tx, as a span write (shared false) or a text
// write (shared true) does, until tx ends.
func LockTracesForTest(ctx context.Context, tx pgx.Tx, project string, traceIDs []string, shared bool) error {
	return lockTraces(ctx, tx, project, traceIDs, shared)
}
