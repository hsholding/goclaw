-- Tasks assigned to a person rather than to an agent.
--
-- team_tasks was built for agents: owner_agent_id names the team member that
-- runs the task. assignee_user_id has existed since the export/import work but
-- nothing ever wrote it, so there was no way to ask "what did I give Thao, and
-- how far along is it" or "how much is on my plate". A task is a person's task
-- when assignee_user_id is set; agent tasks leave it NULL and are unaffected.
--
-- due_at is new: without a deadline there is nothing to follow up on.

ALTER TABLE team_tasks ADD COLUMN due_at TIMESTAMPTZ;

-- "What is assigned to me, still open?" — the query behind every person-facing
-- task list. Partial so agent tasks (the common case) stay out of the index.
CREATE INDEX idx_tt_assignee_scope ON team_tasks(team_id, assignee_user_id, status)
    WHERE assignee_user_id IS NOT NULL;

-- Deadline sweeps: what is due, oldest first, among tasks still open.
CREATE INDEX idx_tt_due ON team_tasks(due_at)
    WHERE due_at IS NOT NULL AND status NOT IN ('completed', 'cancelled');
