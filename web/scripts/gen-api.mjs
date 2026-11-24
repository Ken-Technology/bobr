// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// gen-api writes src/api/schema.ts from api/openapi.yaml. Run it with pnpm gen:api after changing the API;
// CI fails when the committed file is stale.
import { writeFile } from 'node:fs/promises';
import openapiTS, { astToString } from 'openapi-typescript';

const spec = new URL('../../api/openapi.yaml', import.meta.url);
const out = new URL('../src/api/schema.ts', import.meta.url);

const ast = await openapiTS(spec);
const header = [
  '// Copyright 2026 The bobr Authors',
  '// SPDX-License-Identifier: Apache-2.0',
  '',
  '// Generated from api/openapi.yaml by pnpm gen:api (openapi-typescript). Do not edit by hand.',
  '',
  '',
].join('\n');
await writeFile(out, header + astToString(ast));
