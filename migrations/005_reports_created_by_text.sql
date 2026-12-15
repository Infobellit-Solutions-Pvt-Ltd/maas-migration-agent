-- Align report_snapshots.created_by with projects.created_by (TEXT actor ids).
ALTER TABLE report_snapshots
  ALTER COLUMN created_by TYPE TEXT USING created_by::text;
