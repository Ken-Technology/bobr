// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Short names for the cache screen's API schemas. schema.ts is generated from api/openapi.yaml.
import type { components } from '../../api/schema';

type S = components['schemas'];

export type CacheStats = S['CacheStats'];
export type CacheOperationStats = S['CacheOperationStats'];
export type CachePurgeRequest = S['CachePurgeRequest'];
export type CachePurgeResult = S['CachePurgeResult'];
export type CachePolicy = S['CachePolicy'];
export type Resolved = S['Resolved'];
