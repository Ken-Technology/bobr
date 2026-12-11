-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- The name of the key that posted a comment. Its author can name someone else (an admin key importing comments keeps
-- their original author), so deleting one's own comment checks this column, not the author. A comment from before
-- this column has none, and only an admin key deletes it.
ALTER TABLE trace_comments ADD COLUMN IF NOT EXISTS posted_by text;
