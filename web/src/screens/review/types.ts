// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The short names the review screen reads from the generated schema.
import type { components } from '../../api/schema';

type Schemas = components['schemas'];

export type ReviewItem = Schemas['ReviewItem'];
export type ReviewKind = ReviewItem['kind'];
export type ReviewList = Schemas['ReviewList'];
export type ReviewResult = Schemas['ReviewResult'];
export type RetiringList = Schemas['RetiringList'];
export type RetiringRow = RetiringList['models'][number];
export type NamedBy = RetiringRow['named_by'][number];

// Details is a review item's details as the screen reads them: free-form, from outside bobr.
export type Details = Record<string, unknown>;
