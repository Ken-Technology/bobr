-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- The index 1104 built before a release, where it did: capture_off_traces below takes its place. First, so this
-- migration takes its strongest lock on spans once; it reads no table while it holds it.
DROP INDEX IF EXISTS spans_capture_off;

-- The traces that are capture off, one row each. Every write of a trace's text, media or a score's reason reads it
-- under the trace's lock, so the check is one primary-key read however many spans the trace has. pending is true
-- until what the trace stored before it turned capture off is cleaned: the write that turns the trace capture off
-- cleans it in small transactions, and the job observability.capture_off finishes what that write had no time for.
CREATE TABLE capture_off_traces (
  project text NOT NULL,
  trace_id text NOT NULL,
  pending boolean NOT NULL DEFAULT true,
  PRIMARY KEY (project, trace_id));
CREATE INDEX capture_off_traces_pending ON capture_off_traces (project, trace_id) WHERE pending;

-- A span stored or updated with capture_off adds its trace, whichever version of bobr wrote it: a process of an older
-- version, running beside this one during a rolling upgrade, writes capture_off but not this table. It adds the rows
-- in byte order of project, then trace id, so two writes never wait on each other in a cycle.
CREATE FUNCTION spans_note_capture_off() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  INSERT INTO capture_off_traces (project, trace_id)
  SELECT DISTINCT project COLLATE "C", trace_id COLLATE "C" FROM changed_spans WHERE capture_off
  ORDER BY 1, 2
  ON CONFLICT DO NOTHING;
  RETURN NULL;
END $$;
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
