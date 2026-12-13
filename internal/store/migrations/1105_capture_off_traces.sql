-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- The traces that are capture off, one row each: capture_off_traces. Every write of a trace's text, media or a score's
-- reason reads it under the trace's lock, so the check is one primary-key read however many spans the trace has.
-- pending is true until what the trace stored before it turned capture off is cleaned: the write that turns the trace
-- capture off cleans it in small transactions, and the job observability.capture_off finishes what that write had no
-- time for. This migration reads no table whole and takes no lock that waits for a read of spans; the index of
-- capture-off spans that 1104's first form built, where it did, stays.
CREATE TABLE capture_off_traces (
  project text NOT NULL,
  trace_id text NOT NULL,
  pending boolean NOT NULL DEFAULT true,
  PRIMARY KEY (project, trace_id));
CREATE INDEX capture_off_traces_pending ON capture_off_traces (project, trace_id) WHERE pending;

-- A span stored or updated with capture_off adds its trace, whichever version of bobr wrote it: a process of an older
-- version, running beside this one during a rolling upgrade, writes capture_off but not this table.
--
-- A span stored or updated without capture_off on a trace recorded with its cleanup done makes the cleanup pending
-- again, so the job cleans the span and the text stored with it. This version stores no such span: it reads the record
-- under the trace's lock first. An older process does not read it.
--
-- First the statement takes the capture lock of each trace it writes a span of, until its transaction ends. This
-- version's span writes already hold those locks; an older process takes none. So an older process's span write and
-- a cleanup step or a deletion of the trace wait for each other: a cleanup step never finds the trace clean while a
-- span of it is still being written, and a deletion never removes a record that such a span met. It takes the locks
-- and adds the rows in byte order of project, then trace id, as every write takes its trace locks, so two writes never
-- wait on each other in a cycle.
CREATE FUNCTION spans_note_capture_off() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  PERFORM pg_advisory_xact_lock(hashtextextended('bobr.trace/' || s.project || '/' || s.trace_id, 0))
  FROM (SELECT DISTINCT project COLLATE "C" AS project, trace_id COLLATE "C" AS trace_id FROM changed_spans) s
  ORDER BY s.project, s.trace_id;
  INSERT INTO capture_off_traces (project, trace_id)
  SELECT DISTINCT project COLLATE "C", trace_id COLLATE "C" FROM changed_spans WHERE capture_off
  ORDER BY 1, 2
  ON CONFLICT DO NOTHING;
  UPDATE capture_off_traces o SET pending = true
  FROM (SELECT c.project, c.trace_id
    FROM (SELECT DISTINCT project, trace_id FROM changed_spans WHERE NOT capture_off) s
    JOIN capture_off_traces c ON c.project = s.project AND c.trace_id = s.trace_id
    WHERE NOT c.pending ORDER BY c.project COLLATE "C", c.trace_id COLLATE "C" FOR UPDATE OF c) r
  WHERE o.project = r.project AND o.trace_id = r.trace_id;
  RETURN NULL;
END $$;

-- Adding a trigger locks spans against writes, not reads, until this migration commits. It waits for a write of spans
-- in progress, and every span write that comes after waits behind it, so it waits 5 seconds at most: then the
-- migration rolls back, bobr serve exits with a lock timeout, and the next start applies it.
SET LOCAL lock_timeout = '5s';
CREATE TRIGGER spans_capture_off_insert AFTER INSERT ON spans
  REFERENCING NEW TABLE AS changed_spans
  FOR EACH STATEMENT EXECUTE FUNCTION spans_note_capture_off();
CREATE TRIGGER spans_capture_off_update AFTER UPDATE ON spans
  REFERENCING NEW TABLE AS changed_spans
  FOR EACH STATEMENT EXECUTE FUNCTION spans_note_capture_off();

-- The spans stored before this migration. The job observability.capture_off reads them into capture_off_traces a few
-- thousand at a time, in key order after the key this row holds, and deletes the row at the end; until then a trace's
-- check also reads the trace's stored spans. So no migration reads the whole spans table: this one reads one row of it.
CREATE TABLE capture_off_scan (project text NOT NULL, trace_id text NOT NULL, span_id text NOT NULL);
INSERT INTO capture_off_scan SELECT '', '', '' WHERE EXISTS (SELECT 1 FROM spans);
