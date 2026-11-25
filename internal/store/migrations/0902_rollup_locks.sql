-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- The lock of a project's hour of the hourly rollup (observability task 13). A ledger insert takes a shared lock on
-- each hour it writes and holds it until it commits. A refresh takes the hour's lock exclusively, without waiting,
-- before it recomputes the hour, and leaves an hour it cannot lock dirty for a later round. So a refresh never
-- recomputes an hour while an insert into it is still open, whose rows it could not see, and an insert that comes
-- after it waits for the refresh's commit, then marks the hour again.

-- calls_hour_lock_key is the second key of the lock of a project's hour; the first is hashtext('bobr.rollup'). Two
-- hours that share a key only make each other wait.
CREATE FUNCTION calls_hour_lock_key(project text, hour timestamptz) RETURNS integer LANGUAGE sql STABLE AS $$
  SELECT hashtext(project || '/' || (extract(epoch FROM hour)::bigint / 3600)::text)
$$;

-- Marks the UTC hour of every inserted ledger row dirty, once per insert statement, as 0900's version did, after it
-- takes the shared lock of each of those hours. Shared locks never wait on each other, only on a refresh of the hour.
CREATE OR REPLACE FUNCTION calls_mark_hours_dirty() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  PERFORM pg_advisory_xact_lock_shared(hashtext('bobr.rollup'), calls_hour_lock_key(h.project, h.hour))
  FROM (SELECT DISTINCT project, date_trunc('hour', started_at, 'UTC') AS hour FROM new_calls) AS h;
  INSERT INTO calls_hourly_dirty (project, hour)
  SELECT DISTINCT project COLLATE "C", date_trunc('hour', started_at, 'UTC') AS hour FROM new_calls
  ORDER BY 1, 2
  ON CONFLICT DO NOTHING;
  RETURN NULL;
END $$;
