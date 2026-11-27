// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

namespace Bobr.Tests;

// TraceWarningsCollection holds the test classes that listen on the process-wide Trace.Listeners and assert on the
// warning lines OutcomeAsync and ScoreAsync write. Such a listener hears every warning any test writes, so xUnit runs
// this collection on its own: its tests one at a time, after every parallel collection has finished, and no other
// test's warning can reach their listeners.
[CollectionDefinition(Name, DisableParallelization = true)]
public sealed class TraceWarningsCollection
{
    public const string Name = "trace warnings";
}
