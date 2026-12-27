-- One-shot deferred run timestamp on workflows, kept distinct from recurring
-- cron cadences stored in `workflows.schedule`. Cleared once fired.
alter table workflows add column if not exists run_once_at timestamptz;
