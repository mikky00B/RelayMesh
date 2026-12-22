package postgres

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mikky00B/RelayMesh/internal/core"
	"github.com/mikky00B/RelayMesh/internal/store/sqlite"
)

//go:embed schema.sql
var schemaSQL string

// Store implements the cloud-side RelayMesh event relay backed by PostgreSQL (pgx/v5).
type Store struct {
	pool  *pgxpool.Pool
	clock *core.Clock
}

// Open connects to PostgreSQL, verifies reachability, and applies idempotent schema migrations.
func Open(ctx context.Context, connString, nodeID string) (*Store, error) {
	if strings.TrimSpace(connString) == "" {
		return nil, errors.New("postgres connection string cannot be empty")
	}
	pool, err := pgxpool.New(ctx, connString)
	if err != nil {
		return nil, fmt.Errorf("connect postgres: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping postgres: %w", err)
	}
	if _, err := pool.Exec(ctx, schemaSQL); err != nil {
		pool.Close()
		return nil, fmt.Errorf("apply postgres schema: %w", err)
	}
	return &Store{
		pool:  pool,
		clock: core.NewClock(nodeID),
	}, nil
}

// Close closes the underlying connection pool.
func (s *Store) Close() {
	s.pool.Close()
}

// Append writes an immutable EventEnvelope idempotently per (workspace_id, idempotency_key)
// using a workspace advisory lock to guarantee strictly monotonic seq assignment.
func (s *Store) Append(ctx context.Context, env core.EventEnvelope) (core.EventEnvelope, error) {
	if env.WorkspaceID == "" {
		env.WorkspaceID = "default"
	}
	if env.IdempotencyKey == "" {
		env.IdempotencyKey = core.NewEventID()
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return core.EventEnvelope{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Serialize seq allocation per workspace.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, env.WorkspaceID); err != nil {
		return core.EventEnvelope{}, err
	}

	existing, found, err := getEventByIdempotencyTx(ctx, tx, env.WorkspaceID, env.IdempotencyKey)
	if err != nil {
		return core.EventEnvelope{}, err
	}
	if found {
		return existing, nil
	}

	var maxSeq int64
	if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(seq), 0) FROM events WHERE workspace_id = $1`, env.WorkspaceID).Scan(&maxSeq); err != nil {
		return core.EventEnvelope{}, err
	}

	if env.EventID == "" {
		env.EventID = core.NewEventID()
	}
	env.Seq = maxSeq + 1
	if env.TraceID == "" {
		env.TraceID = env.EventID
	}
	var ts time.Time
	if env.TS == "" {
		ts = time.Now().UTC()
		env.TS = ts.Format(time.RFC3339Nano)
	} else if parsed, err := time.Parse(time.RFC3339Nano, env.TS); err == nil {
		ts = parsed.UTC()
	} else {
		ts = time.Now().UTC()
		env.TS = ts.Format(time.RFC3339Nano)
	}
	if env.HLC == "" {
		env.HLC = s.clock.Next()
	} else {
		_ = s.clock.Observe(env.HLC)
	}
	if env.SchemaVersion == 0 {
		env.SchemaVersion = 1
	}
	if env.Taint.Sources == nil {
		env.Taint.Sources = []string{}
	}
	if len(env.Payload) == 0 {
		env.Payload = json.RawMessage(`{}`)
	}

	sourcesJSON, _ := json.Marshal(env.Taint.Sources)
	_, err = tx.Exec(ctx, `
		INSERT INTO events (
			event_id, seq, workspace_id, thread_id, task_id, trace_id,
			causation_id, correlation_id, ts, hlc,
			actor_kind, actor_id, actor_adapter, trust_tier,
			tainted, taint_sources, idempotency_key, schema_version, type, payload
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20)`,
		env.EventID, env.Seq, env.WorkspaceID, nullStr(env.ThreadID), nullStr(env.TaskID), env.TraceID,
		nullStr(env.CausationID), nullStr(env.CorrelationID), ts, env.HLC,
		string(env.Actor.Kind), env.Actor.ID, nullStr(env.Actor.Adapter), string(env.Actor.TrustTier),
		env.Taint.Tainted, string(sourcesJSON), env.IdempotencyKey, env.SchemaVersion, env.Type, string(env.Payload),
	)
	if err != nil {
		return core.EventEnvelope{}, fmt.Errorf("insert event: %w", err)
	}

	for _, src := range env.Taint.Sources {
		if _, err := tx.Exec(ctx, `
			INSERT INTO taint_lineage (derived_event_id, source_event_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`,
			env.EventID, src,
		); err != nil {
			return core.EventEnvelope{}, err
		}
	}

	if err := applyProjectionTx(ctx, tx, env); err != nil {
		return core.EventEnvelope{}, fmt.Errorf("apply projection for %s: %w", env.Type, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return core.EventEnvelope{}, err
	}
	return env, nil
}

func applyProjectionTx(ctx context.Context, tx pgx.Tx, env core.EventEnvelope) error {
	switch env.Type {
	case core.EventTaskCreated:
		var p core.TaskCreatedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		depsJSON, _ := json.Marshal(p.Contract.DependsOn)
		contractJSON, _ := json.Marshal(p.Contract)
		sourcesJSON, _ := json.Marshal(env.Taint.Sources)
		_, err := tx.Exec(ctx, `
			INSERT INTO tasks_view (
				task_id, workspace_id, title, state, assigned_agent,
				depends_on_json, contract_json, hop_count, turn_count, cost_usd,
				tainted, taint_sources, branch, updated_seq
			) VALUES ($1,$2,$3,$4,$5,$6,$7,0,0,0.0,$8,$9,$10,$11)
			ON CONFLICT (task_id) DO NOTHING`,
			p.TaskID, env.WorkspaceID, p.Title, core.TaskStateQueued, nullStr(p.Contract.PreferredAgent),
			string(depsJSON), string(contractJSON), env.Taint.Tainted, string(sourcesJSON), nullStr(p.Contract.Branch), env.Seq,
		)
		return err

	case core.EventGateTriggered:
		var p core.GateTriggeredPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO gates_view (gate_id, workspace_id, task_id, reason, severity, status, context_summary, created_seq)
			VALUES ($1,$2,$3,$4,$5,'open',$6,$7)
			ON CONFLICT (gate_id) DO NOTHING`,
			p.GateID, env.WorkspaceID, p.TaskID, p.Reason, p.Severity, p.ContextSummary, env.Seq,
		); err != nil {
			return err
		}
		if p.TaskID != "" {
			_, err := tx.Exec(ctx, `UPDATE tasks_view SET state = $1, updated_seq = $2 WHERE task_id = $3 AND workspace_id = $4`,
				core.TaskStateInputRequired, env.Seq, p.TaskID, env.WorkspaceID)
			return err
		}

	case core.EventGateResolved:
		var p core.GateResolvedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		resJSON, _ := json.Marshal(p)
		_, err := tx.Exec(ctx, `
			UPDATE gates_view SET status = 'resolved', resolution_json = $1, resolved_seq = $2
			WHERE gate_id = $3 AND workspace_id = $4`,
			string(resJSON), env.Seq, p.GateID, env.WorkspaceID,
		)
		return err
	}
	return nil
}

// ListEventsSince returns events with seq > afterSeq ordered ascending.
func (s *Store) ListEventsSince(ctx context.Context, workspaceID string, afterSeq int64, limit int) ([]core.EventEnvelope, error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.pool.Query(ctx, `
		SELECT event_id, seq, workspace_id, COALESCE(thread_id,''), COALESCE(task_id,''), trace_id,
		       COALESCE(causation_id,''), COALESCE(correlation_id,''), ts, hlc,
		       actor_kind, actor_id, COALESCE(actor_adapter,''), trust_tier,
		       tainted, taint_sources::text, idempotency_key, schema_version, type, payload::text
		FROM events WHERE workspace_id = $1 AND seq > $2 ORDER BY seq ASC LIMIT $3`,
		workspaceID, afterSeq, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]core.EventEnvelope, 0)
	for rows.Next() {
		env, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, env)
	}
	return out, rows.Err()
}

// GetSyncCursor returns durable push/pull watermarks for peerID in workspaceID.
func (s *Store) GetSyncCursor(ctx context.Context, peerID, workspaceID string) (pushedSeq, pulledSeq int64, err error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	err = s.pool.QueryRow(ctx, `
		SELECT last_pushed_seq, last_pulled_seq FROM sync_cursors
		WHERE peer_id = $1 AND workspace_id = $2`, peerID, workspaceID,
	).Scan(&pushedSeq, &pulledSeq)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, 0, nil
	}
	return pushedSeq, pulledSeq, err
}

// SetSyncCursor updates durable push/pull watermarks for peerID in workspaceID.
func (s *Store) SetSyncCursor(ctx context.Context, peerID, workspaceID string, pushedSeq, pulledSeq int64) error {
	if workspaceID == "" {
		workspaceID = "default"
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO sync_cursors (peer_id, workspace_id, last_pushed_seq, last_pulled_seq, updated_at)
		VALUES ($1, $2, $3, $4, NOW())
		ON CONFLICT (peer_id, workspace_id) DO UPDATE SET
			last_pushed_seq = EXCLUDED.last_pushed_seq,
			last_pulled_seq = EXCLUDED.last_pulled_seq,
			updated_at = NOW()`,
		peerID, workspaceID, pushedSeq, pulledSeq,
	)
	return err
}

// ListGates returns Human Gates filtered by status ("" returns all).
func (s *Store) ListGates(ctx context.Context, workspaceID, status string) ([]core.GateSummary, error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	var rows pgx.Rows
	var err error
	if status != "" {
		rows, err = s.pool.Query(ctx, `
			SELECT gate_id, task_id, reason, severity, context_summary FROM gates_view
			WHERE workspace_id = $1 AND status = $2 ORDER BY created_seq DESC`, workspaceID, status)
	} else {
		rows, err = s.pool.Query(ctx, `
			SELECT gate_id, task_id, reason, severity, context_summary FROM gates_view
			WHERE workspace_id = $1 ORDER BY created_seq DESC`, workspaceID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]core.GateSummary, 0)
	for rows.Next() {
		var g core.GateSummary
		if err := rows.Scan(&g.GateID, &g.TaskID, &g.Reason, &g.Severity, &g.Summary); err == nil {
			out = append(out, g)
		}
	}
	return out, rows.Err()
}

// ResolveGate resolves an open gate and appends gate.resolved.
func (s *Store) ResolveGate(ctx context.Context, workspaceID, gateID, resolvedBy, decision, note, idem string) error {
	if workspaceID == "" {
		workspaceID = "default"
	}
	var taskID, status string
	if err := s.pool.QueryRow(ctx, `SELECT task_id, status FROM gates_view WHERE gate_id = $1 AND workspace_id = $2`, gateID, workspaceID).Scan(&taskID, &status); err != nil {
		return err
	}
	if status != "open" {
		return fmt.Errorf("gate %q is already %q", gateID, status)
	}
	payload, _ := json.Marshal(core.GateResolvedPayload{
		GateID: gateID, TaskID: taskID, ResolvedBy: resolvedBy, Decision: decision, OverrideInstructions: note,
	})
	_, err := s.Append(ctx, core.EventEnvelope{
		WorkspaceID:    workspaceID,
		TaskID:         taskID,
		Actor:          core.Actor{Kind: core.ActorHuman, ID: resolvedBy, TrustTier: core.TrustT2Privileged},
		IdempotencyKey: idem,
		Type:           core.EventGateResolved,
		Payload:        payload,
	})
	return err
}

// WorkspaceStats returns aggregate workspace counters.
func (s *Store) WorkspaceStats(ctx context.Context, workspaceID string) (sqlite.WorkspaceStats, error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	stats := sqlite.WorkspaceStats{
		WorkspaceID:  workspaceID,
		TasksByState: map[string]int{},
	}
	_ = s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM events WHERE workspace_id = $1`, workspaceID).Scan(&stats.EventCount)
	_ = s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM artifacts_view WHERE workspace_id = $1`, workspaceID).Scan(&stats.ArtifactCount)
	_ = s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM leases_view WHERE workspace_id = $1`, workspaceID).Scan(&stats.ActiveLeases)
	_ = s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM gates_view WHERE workspace_id = $1 AND status = 'open'`, workspaceID).Scan(&stats.OpenGates)
	return stats, nil
}

func getEventByIdempotencyTx(ctx context.Context, tx pgx.Tx, workspaceID, key string) (core.EventEnvelope, bool, error) {
	row := tx.QueryRow(ctx, `
		SELECT event_id, seq, workspace_id, COALESCE(thread_id,''), COALESCE(task_id,''), trace_id,
		       COALESCE(causation_id,''), COALESCE(correlation_id,''), ts, hlc,
		       actor_kind, actor_id, COALESCE(actor_adapter,''), trust_tier,
		       tainted, taint_sources::text, idempotency_key, schema_version, type, payload::text
		FROM events WHERE workspace_id = $1 AND idempotency_key = $2`, workspaceID, key)
	env, err := scanEvent(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return core.EventEnvelope{}, false, nil
	}
	if err != nil {
		return core.EventEnvelope{}, false, err
	}
	return env, true, nil
}

type scannable interface {
	Scan(dest ...any) error
}

func scanEvent(r scannable) (core.EventEnvelope, error) {
	var env core.EventEnvelope
	var ts time.Time
	var actorKind, trustTier, sourcesJSON, payloadStr string
	err := r.Scan(
		&env.EventID, &env.Seq, &env.WorkspaceID, &env.ThreadID, &env.TaskID, &env.TraceID,
		&env.CausationID, &env.CorrelationID, &ts, &env.HLC,
		&actorKind, &env.Actor.ID, &env.Actor.Adapter, &trustTier,
		&env.Taint.Tainted, &sourcesJSON, &env.IdempotencyKey, &env.SchemaVersion, &env.Type, &payloadStr,
	)
	if err != nil {
		return core.EventEnvelope{}, err
	}
	env.TS = ts.UTC().Format(time.RFC3339Nano)
	env.Actor.Kind = core.ActorKind(actorKind)
	env.Actor.TrustTier = core.TrustTier(trustTier)
	_ = json.Unmarshal([]byte(sourcesJSON), &env.Taint.Sources)
	env.Payload = json.RawMessage(payloadStr)
	return env, nil
}

func nullStr(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return &s
}
