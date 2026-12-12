-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- tests.output_days is 0 to 36500 days from this release. An older release took any whole number, and a settings
-- object that does not decode is left out of its project whole, its defaults and members included. So this sets each
-- stored value out of range once, to what it meant: below 0 meant the default, 90 days, so the key goes, since absent
-- means 90 too; above 36500 becomes 36500, since both keep an output more than 100 years. Each object it changes gets
-- a new version and a change row by actor migration (kind system), so the project's history shows the change. It
-- locks each project's change ids, as every write does, so they commit in order.
--
-- Then the database refuses such a value in a live settings object: a process of an older release, during a rolling
-- upgrade, gets an error for that write and stores nothing, so the settings stay readable. This release's own writes
-- refuse it before the database sees it.
SELECT pg_advisory_xact_lock(hashtext('bobr.changes'), hashtext(project))
FROM (SELECT project FROM registry_objects
      WHERE kind = 'settings' AND NOT deleted AND jsonb_typeof(spec #> '{tests,output_days}') = 'number'
        AND (spec #> '{tests,output_days}' < '0' OR spec #> '{tests,output_days}' > '36500')
      GROUP BY project ORDER BY project COLLATE "C") p;

WITH fixed AS (
  UPDATE registry_objects o
  SET version = o.version + 1, updated_at = now(), updated_by = 'migration',
      spec = CASE WHEN o.spec #> '{tests,output_days}' < '0' THEN o.spec #- '{tests,output_days}'
                  ELSE jsonb_set(o.spec, '{tests,output_days}', '36500') END
  FROM registry_objects prev
  WHERE prev.project = o.project AND prev.kind = o.kind AND prev.name = o.name
    AND o.kind = 'settings' AND NOT o.deleted AND jsonb_typeof(o.spec #> '{tests,output_days}') = 'number'
    AND (o.spec #> '{tests,output_days}' < '0' OR o.spec #> '{tests,output_days}' > '36500')
  RETURNING o.project, o.kind, o.name, o.version, prev.spec AS before, o.spec AS after)
INSERT INTO registry_changes (project, kind, name, version, before, after, reason, actor, actor_kind)
SELECT project, kind, name, version, before, after,
  CASE WHEN after #> '{tests,output_days}' IS NULL
    THEN 'migration 0504: tests.output_days below 0 removed; the default, 90 days, applies as before'
    ELSE 'migration 0504: tests.output_days above 36500 set to 36500' END,
  'migration', 'system'
FROM fixed ORDER BY project COLLATE "C";

DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_constraint
      WHERE conrelid = 'registry_objects'::regclass AND conname = 'registry_objects_settings_output_days') THEN
    ALTER TABLE registry_objects ADD CONSTRAINT registry_objects_settings_output_days
      CHECK (deleted OR kind <> 'settings' OR jsonb_typeof(spec #> '{tests,output_days}') IS DISTINCT FROM 'number'
        OR spec #> '{tests,output_days}' BETWEEN '0' AND '36500');
  END IF;
END
$$;
