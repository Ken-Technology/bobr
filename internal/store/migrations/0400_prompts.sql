-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- Prompts: read version N of an object directly, and a prompt's calls by time for the stats route.
CREATE INDEX registry_changes_version ON registry_changes (project, kind, name, version);
CREATE INDEX calls_prompt ON calls (project, prompt_name, started_at DESC) WHERE prompt_name <> '';
