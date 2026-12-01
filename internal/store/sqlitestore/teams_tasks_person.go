//go:build sqlite || sqliteonly

package sqlitestore

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// personTaskWhere builds the WHERE clause shared by the list and the count,
// so the two can never drift and report different totals. It mirrors the
// PostgreSQL version in internal/store/pg/teams_tasks_person.go; the only
// differences are SQLite's `?` placeholders and binding the clock rather than
// calling now() in SQL.
//
// Every value is bound; nothing from the caller is concatenated into the SQL.
func personTaskWhere(ctx context.Context, q store.TeamTaskPersonQuery) (string, []any, error) {
	var b strings.Builder
	args := []any{q.TeamID}

	b.WriteString("WHERE t.team_id = ? AND t.assignee_user_id IS NOT NULL AND t.assignee_user_id <> ''")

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
		b.WriteString(" AND t.assignee_user_id = ?")
	}
	if q.Requester != "" {
		args = append(args, q.Requester)
		b.WriteString(" AND t.user_id = ?")
	}
	// The visibility fence: a party to the task is either side of it.
	if q.Involving != "" {
		args = append(args, q.Involving, q.Involving)
		b.WriteString(" AND (t.assignee_user_id = ? OR t.user_id = ?)")
	}
	if q.Overdue {
		args = append(args, time.Now())
		b.WriteString(" AND t.due_at IS NOT NULL AND t.due_at < ? AND t.status NOT IN ('completed','cancelled')")
	}

	if !store.IsCrossTenant(ctx) {
		tid := store.TenantIDFromContext(ctx)
		if tid == uuid.Nil {
			return "", nil, fmt.Errorf("tenant_id required")
		}
		args = append(args, tid)
		b.WriteString(" AND t.tenant_id = ?")
	}

	return b.String(), args, nil
}

// ListPersonTasks returns the tasks people gave each other, nearest deadline
// first. A task with no deadline sorts after the dated ones rather than
// jumping the queue, then by priority, then oldest first.
func (s *SQLiteTeamStore) ListPersonTasks(ctx context.Context, q store.TeamTaskPersonQuery) ([]store.TeamTaskData, error) {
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
	args = append(args, limit, offset)

	rows, err := s.db.QueryContext(ctx,
		`SELECT `+taskSelectCols+`
		 `+taskJoinClause+`
		 `+where+`
		 ORDER BY t.due_at IS NULL, t.due_at ASC, t.priority DESC, t.created_at ASC
		 LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanTaskRowsJoined(rows)
}

// CountPersonTasks answers "how many" without carrying the rows back, for
// replies that only state a number.
func (s *SQLiteTeamStore) CountPersonTasks(ctx context.Context, q store.TeamTaskPersonQuery) (int, error) {
	where, args, err := personTaskWhere(ctx, q)
	if err != nil {
		return 0, err
	}
	var n int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM team_tasks t `+where, args...).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}
