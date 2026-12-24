-- Echo v1.2 Rsync MEA extensions: endpoints, sync_options, warnings, failure_reason, progress.

ALTER TABLE migration_records
  ADD COLUMN IF NOT EXISTS rsync_source JSONB NOT NULL DEFAULT '{}'::jsonb,
  ADD COLUMN IF NOT EXISTS rsync_destination JSONB NOT NULL DEFAULT '{}'::jsonb,
  ADD COLUMN IF NOT EXISTS rsync_sync_options JSONB NOT NULL DEFAULT '{}'::jsonb,
  ADD COLUMN IF NOT EXISTS rsync_recovery_enabled BOOLEAN NOT NULL DEFAULT TRUE,
  ADD COLUMN IF NOT EXISTS rsync_warnings JSONB NOT NULL DEFAULT '[]'::jsonb,
  ADD COLUMN IF NOT EXISTS rsync_failure_reason TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS rsync_progress_percent INT NOT NULL DEFAULT 0;

ALTER TABLE project_vms
  ADD COLUMN IF NOT EXISTS rsync_failure_reason TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS rsync_progress_percent INT NOT NULL DEFAULT 0;
