// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Short names for the catalog's schemas and answers. schema.ts is generated from api/openapi.yaml.
import type { components, paths } from '../../api/schema';

type S = components['schemas'];
type Answer<P extends keyof paths> = paths[P] extends { get: { responses: { 200: { content: { 'application/json': infer T } } } } } ? T : never;

export type CatalogModel = S['CatalogModel'];
export type Offer = S['Offer'];
export type CatalogChange = S['CatalogChange'];
export type Listing = S['Listing'];
export type ListingList = S['ListingList'];
export type CatalogDiff = Answer<'/admin/v1/catalog/diff'>;
export type CatalogModelList = Answer<'/admin/v1/catalog/models'>;
export type CatalogModelDetail = Answer<'/admin/v1/catalog/models/{lab}/{model}'>;
