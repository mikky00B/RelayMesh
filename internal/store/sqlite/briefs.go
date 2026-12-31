package sqlite

import (
	"context"
	"fmt"
	"time"

	"github.com/mikky00B/RelayMesh/internal/notify"
)

// SaveBrief persists a queued pull-only brief in SQLite.
func (s *Store) SaveBrief(ctx context.Context, b notify.QueuedBrief) error {
	acked := 0
	if b.Acked {
		acked = 1
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO queued_briefs (
			brief_id, workspace_id, task_id, agent_id, prompt_stub, brief_markdown, created_at, acked, acked_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(brief_id) DO UPDATE SET
			acked = excluded.acked,
			acked_at = excluded.acked_at`,
		b.BriefID, b.WorkspaceID, b.TaskID, b.AgentID, b.PromptStub, b.BriefMarkdown, b.CreatedAt, acked, b.AckedAt,
	)
	if err != nil {
		return fmt.Errorf("save queued brief: %w", err)
	}
	return nil
}

// ListPendingBriefs returns unacknowledged queued briefs for agentID (or all agents if empty).
func (s *Store) ListPendingBriefs(ctx context.Context, agentID string) ([]notify.QueuedBrief, error) {
	query := `
		SELECT brief_id, workspace_id, task_id, agent_id, prompt_stub, brief_markdown, created_at
		FROM queued_briefs
		WHERE acked = 0`
	var args []any
	if agentID != "" {
		query += ` AND agent_id = ?`
		args = append(args, agentID)
	}
	query += ` ORDER BY created_at ASC`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]notify.QueuedBrief, 0)
	for rows.Next() {
		var b notify.QueuedBrief
		if err := rows.Scan(&b.BriefID, &b.WorkspaceID, &b.TaskID, &b.AgentID, &b.PromptStub, &b.BriefMarkdown, &b.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// AckBrief marks a persisted queued brief as acknowledged.
func (s *Store) AckBrief(ctx context.Context, briefID string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	res, err := s.db.ExecContext(ctx, `UPDATE queued_briefs SET acked = 1, acked_at = ? WHERE brief_id = ?`, now, briefID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("brief %q not found", briefID)
	}
	return nil
}
