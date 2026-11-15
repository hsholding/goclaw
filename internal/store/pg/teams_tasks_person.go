package pg

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// personTaskWhere builds the WHERE clause shared by the list and the count,
// so the two can never drift and report different totals.
//
// Every value is bound as a positional parameter; nothing from the caller is
// ever concatenated into the SQL. The clause always restricts to tasks that
// name a person, which is what separates them from agent work.
func personTaskWhere(ctx context.Context, q store.TeamTaskPersonQuery) (string, []any, error) {
	var b strings.Builder
	args := []any{q.TeamID}

	b.WriteString("WHERE t.team_id = $1 AND t.assignee_user_id IS NOT NULL AND t.assignee_user_id <> ''")

	switch q.Status {
	case store.TeamTaskFilterActive:
		b.WriteString(" AND t.status NOT IN ('completed','cancelled')")
	case store.TeamTaskFilterInReview:
		b.WriteString(" AND t.status = 'in_review'")
	case store.TeamTaskFilterCompleted:
		b.WriteString(" AND t.status IN ('completed','cancelled')")
	}

	if q.Assignee != "" {
		args = append(args, q.Assignee)
		fmt.Fprintf(&b, " AND t.assignee_user_id = $%d", len(args))
	}
	if q.Requester != "" {
		args = append(args, q.Requester)
		fmt.Fprintf(&b, " AND t.user_id = $%d", len(args))
	}
	// The visibility fence: a party to the task is either side of it.
	if q.Involving != "" {
		args = append(args, q.Involving)
		fmt.Fprintf(&b, " AND (t.assignee_user_id = $%d OR t.user_id = $%d)", len(args), len(args))
	}
	if q.Overdue {
		args = append(args, time.Now())
		fmt.Fprintf(&b,
			" AND t.due_at IS NOT NULL AND t.due_at < $%d AND t.status NOT IN ('completed','cancelled')",
			len(args))
	}

	if !store.IsCrossTenant(ctx) {
		tid := store.TenantIDFromContext(ctx)
		if tid == uuid.Nil {
			return "", nil, fmt.Errorf("tenant_id required")
		}
		args = append(args, tid)
		fmt.Fprintf(&b, " AND t.tenant_id = $%d", len(args))
	}

	return b.String(), args, nil
}

// ListPersonTasks returns the tasks people gave each other, nearest deadline
// first. A task with no deadline sorts after the dated ones rather than
// jumping the queue, then by priority, then oldest first.
func (s *PGTeamStore) ListPersonTasks(ctx context.Context, q store.TeamTaskPersonQuery) ([]store.TeamTaskData, error) {
	where, args, err := personTaskWhere(ctx, q)
	if err != nil {
		return nil, err
	}

	limit := q.Limit
	if limit <= 0 || limit > maxListTasksRows {
		limit = maxListTasksRows
	}
	offset := q.Offset
	if offset < 0 {
		offset = 0
	}
	args = append(args, limit)
	limitPos := len(args)
	args = append(args, offset)
	offsetPos := len(args)

	rows, err := s.db.QueryContext(ctx,
		`SELECT `+taskSelectCols+`
		 `+taskJoinClause+`
		 `+where+`
		 ORDER BY t.due_at ASC NULLS LAST, t.priority DESC, t.created_at ASC`+
			fmt.Sprintf(" LIMIT $%d OFFSET $%d", limitPos, offsetPos), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanTaskRowsJoined(rows)
}

// CountPersonTasks answers "how many" without carrying the rows back, for
// replies that only state a number.
func (s *PGTeamStore) CountPersonTasks(ctx context.Context, q store.TeamTaskPersonQuery) (int, error) {
	where, args, err := personTaskWhere(ctx, q)
	if err != nil {
		return 0, err
	}
	var n int
	err = s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM team_tasks t `+where, args...).Scan(&n)
	if err != nil {
		return 0, err
	}
	return n, nil
}
