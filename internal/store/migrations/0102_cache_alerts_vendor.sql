-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- The vendor a cache alert is about, "" for an event that is not per vendor (cache workstream). Predictions are per
-- vendor, so cache.below_prediction is kept once per vendor and day: a second vendor's drop on the same day is no
-- longer lost behind the first. Events stored before this migration keep vendor "".
ALTER TABLE cache_alerts ADD COLUMN vendor text NOT NULL DEFAULT '';
ALTER TABLE cache_alerts DROP CONSTRAINT cache_alerts_once;
ALTER TABLE cache_alerts ADD CONSTRAINT cache_alerts_once UNIQUE (project, type, operation, variant, vendor, day);
