-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- thinking_caller is the thinking level the request asked, after the prompt fill, whether or not the
-- registry replaced it. thinking_asked stays the level the call ran with. Older rows keep ''.
ALTER TABLE calls ADD COLUMN thinking_caller text NOT NULL DEFAULT '';
