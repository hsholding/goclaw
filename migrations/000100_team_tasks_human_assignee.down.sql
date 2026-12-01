DROP INDEX IF EXISTS idx_tt_due;
DROP INDEX IF EXISTS idx_tt_assignee_scope;
ALTER TABLE team_tasks DROP COLUMN IF EXISTS due_at;
