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
	if err := ensureTaskWakeColumns(ctx, pool); err != nil {
		pool.Close()
		return nil, fmt.Errorf("migrate postgres tasks_view wake columns: %w", err)
	}
	return &Store{
		pool:  pool,
		clock: core.NewClock(nodeID),
	}, nil
}

func ensureTaskWakeColumns(ctx context.Context, pool *pgxpool.Pool) error {
	stmts := []string{
		`ALTER TABLE tasks_view ADD COLUMN IF NOT EXISTS wake_status TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE tasks_view ADD COLUMN IF NOT EXISTS wake_run_ref TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE tasks_view ADD COLUMN IF NOT EXISTS wake_agent TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE tasks_view ADD COLUMN IF NOT EXISTS wake_started_at TIMESTAMPTZ`,
		`ALTER TABLE tasks_view ADD COLUMN IF NOT EXISTS wake_ended_at TIMESTAMPTZ`,
		`ALTER TABLE tasks_view ADD COLUMN IF NOT EXISTS wake_duration_ms BIGINT NOT NULL DEFAULT 0`,
		`ALTER TABLE tasks_view ADD COLUMN IF NOT EXISTS wake_error TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE tasks_view ADD COLUMN IF NOT EXISTS wake_summary TEXT NOT NULL DEFAULT ''`,
	}
	for _, stmt := range stmts {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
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
	envTS := parseEventTime(env.TS)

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

	case core.EventTaskAssigned:
		var p core.TaskAssignedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		if p.Requeue {
			_, err := tx.Exec(ctx, `
				UPDATE tasks_view
				SET state = $1,
				    assigned_agent = $2,
				    wake_status = '',
				    wake_run_ref = '',
				    wake_started_at = NULL,
				    wake_ended_at = NULL,
				    wake_duration_ms = 0,
				    wake_error = '',
				    wake_summary = '',
				    updated_seq = $3
				WHERE task_id = $4 AND workspace_id = $5`,
				core.TaskStateQueued, nullStr(p.AgentID), env.Seq, p.TaskID, env.WorkspaceID,
			)
			return err
		}
		_, err := tx.Exec(ctx, `
			UPDATE tasks_view
			SET assigned_agent = $1, updated_seq = $2
			WHERE task_id = $3 AND workspace_id = $4`,
			nullStr(p.AgentID), env.Seq, p.TaskID, env.WorkspaceID,
		)
		return err

	case core.EventTaskCancelled:
		var p core.TaskCancelledPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			UPDATE tasks_view
			SET state = $1,
			    wake_summary = CASE WHEN $2 != '' THEN $2 ELSE wake_summary END,
			    updated_seq = $3
			WHERE task_id = $4 AND workspace_id = $5`,
			core.TaskStateCancelled, p.Reason, env.Seq, p.TaskID, env.WorkspaceID,
		)
		return err

	case core.EventTaskStarted, "task.claimed":
		var p core.TaskStartedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		taskID := p.TaskID
		if taskID == "" {
			taskID = env.TaskID
		}
		agentID := p.AgentID
		if agentID == "" {
			agentID = env.Actor.ID
		}
		_, err := tx.Exec(ctx, `
			UPDATE tasks_view
			SET state = $1, assigned_agent = $2, turn_count = turn_count + 1, updated_seq = $3
			WHERE task_id = $4 AND workspace_id = $5`,
			core.TaskStateRunning, nullStr(agentID), env.Seq, taskID, env.WorkspaceID,
		)
		return err

	case core.EventTaskHandoffRequested:
		var p core.TaskHandoffRequestedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		if err := mergeTaskTaintTx(ctx, tx, env.WorkspaceID, p.TaskID, env.Taint); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			UPDATE tasks_view
			SET state = $1, assigned_agent = $2, hop_count = $3, updated_seq = $4
			WHERE task_id = $5 AND workspace_id = $6`,
			core.TaskStateQueued, nullStr(p.ToAgent), p.HopCount, env.Seq, p.TaskID, env.WorkspaceID,
		)
		return err

	case core.EventTaskCompleted:
		var p core.TaskCompletedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			UPDATE tasks_view SET state = $1, updated_seq = $2 WHERE task_id = $3 AND workspace_id = $4`,
			core.TaskStateCompleted, env.Seq, p.TaskID, env.WorkspaceID,
		)
		return err

	case core.EventTaskFailed:
		var p core.TaskFailedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		if p.Retryable {
			_, err := tx.Exec(ctx, `
				UPDATE tasks_view
				SET state = $1,
				    wake_status = '',
				    wake_run_ref = '',
				    wake_started_at = NULL,
				    wake_ended_at = NULL,
				    wake_duration_ms = 0,
				    wake_error = '',
				    wake_summary = '',
				    updated_seq = $2
				WHERE task_id = $3 AND workspace_id = $4`,
				core.TaskStateQueued, env.Seq, p.TaskID, env.WorkspaceID,
			)
			return err
		}
		_, err := tx.Exec(ctx, `
			UPDATE tasks_view SET state = $1, updated_seq = $2 WHERE task_id = $3 AND workspace_id = $4`,
			core.TaskStateFailed, env.Seq, p.TaskID, env.WorkspaceID,
		)
		return err

	case core.EventWakeupDispatched:
		var p core.WakeupDispatchedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			UPDATE tasks_view
			SET wake_status = 'dispatched',
			    wake_agent = CASE WHEN $1 != '' THEN $1 ELSE wake_agent END,
			    wake_started_at = $2,
			    wake_ended_at = NULL,
			    wake_error = '',
			    updated_seq = $3
			WHERE task_id = $4 AND workspace_id = $5`,
			p.AgentID, envTS, env.Seq, p.TaskID, env.WorkspaceID,
		)
		return err

	case core.EventWakeupAcked:
		var p core.WakeupAckedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		if env.TaskID == "" {
			return nil
		}
		wakeStatus := "running"
		wakeErr := ""
		if !p.Accepted {
			wakeStatus = "fallback"
			wakeErr = p.FallbackReason
		}
		_, err := tx.Exec(ctx, `
			UPDATE tasks_view
			SET wake_status = $1,
			    wake_agent = CASE WHEN $2 != '' THEN $2 ELSE wake_agent END,
			    wake_run_ref = CASE WHEN $3 != '' THEN $3 ELSE wake_run_ref END,
			    wake_started_at = COALESCE(wake_started_at, $4),
			    wake_error = CASE WHEN $5 != '' THEN $5 ELSE wake_error END,
			    state = CASE WHEN $6 AND state = $7 THEN $8 ELSE state END,
			    updated_seq = $9
			WHERE task_id = $10 AND workspace_id = $11`,
			wakeStatus, p.AgentID, p.RunRef, envTS, wakeErr,
			p.Accepted, core.TaskStateQueued, core.TaskStateRunning,
			env.Seq, env.TaskID, env.WorkspaceID,
		)
		return err

	case core.EventWakeupFallbackToHuman:
		var p core.WakeupFallbackPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			UPDATE tasks_view
			SET wake_status = 'fallback',
			    wake_agent = CASE WHEN $1 != '' THEN $1 ELSE wake_agent END,
			    wake_ended_at = $2,
			    wake_error = $3,
			    wake_summary = $3,
			    updated_seq = $4
			WHERE task_id = $5 AND workspace_id = $6`,
			p.AgentID, envTS, p.Reason, env.Seq, p.TaskID, env.WorkspaceID,
		)
		return err

	case core.EventWakeupCompleted:
		var p core.WakeupCompletedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			UPDATE tasks_view
			SET wake_status = 'completed',
			    wake_agent = CASE WHEN $1 != '' THEN $1 ELSE wake_agent END,
			    wake_run_ref = $2,
			    wake_ended_at = $3,
			    wake_duration_ms = $4,
			    wake_error = '',
			    wake_summary = $5,
			    updated_seq = $6
			WHERE task_id = $7 AND workspace_id = $8`,
			p.AgentID, p.RunRef, envTS, p.DurationMs, p.OutputSummary, env.Seq, p.TaskID, env.WorkspaceID,
		)
		return err

	case core.EventWakeupFailed:
		var p core.WakeupFailedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		wakeStatus := "failed"
		if p.Reason == "timeout" {
			wakeStatus = "timed_out"
		}
		summary := p.OutputSummary
		if summary == "" {
			summary = p.Reason
		} else if p.Reason != "" && !strings.Contains(summary, p.Reason) {
			summary = p.Reason + ": " + summary
		}
		_, err := tx.Exec(ctx, `
			UPDATE tasks_view
			SET wake_status = $1,
			    wake_agent = CASE WHEN $2 != '' THEN $2 ELSE wake_agent END,
			    wake_run_ref = $3,
			    wake_ended_at = $4,
			    wake_duration_ms = $5,
			    wake_error = $6,
			    wake_summary = $7,
			    updated_seq = $8
			WHERE task_id = $9 AND workspace_id = $10`,
			wakeStatus, p.AgentID, p.RunRef, envTS, p.DurationMs, p.Reason, summary, env.Seq, p.TaskID, env.WorkspaceID,
		)
		return err

	case core.EventLeaseAcquired:
		var p core.LeaseAcquiredPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		expTS := parseEventTime(p.ExpiresAt)
		_, err := tx.Exec(ctx, `
			INSERT INTO leases_view (lease_id, workspace_id, resource_uri, holder_id, task_id, fencing_token, expires_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7)
			ON CONFLICT (resource_uri) DO UPDATE SET
				lease_id = EXCLUDED.lease_id,
				workspace_id = EXCLUDED.workspace_id,
				holder_id = EXCLUDED.holder_id,
				task_id = EXCLUDED.task_id,
				fencing_token = EXCLUDED.fencing_token,
				expires_at = EXCLUDED.expires_at`,
			p.LeaseID, env.WorkspaceID, p.ResourceURI, p.HolderID, p.TaskID, p.FencingToken, expTS,
		)
		return err

	case core.EventLeaseReleased, core.EventLeaseExpired:
		var p core.LeaseReleasedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		if p.LeaseID != "" {
			_, err := tx.Exec(ctx, `DELETE FROM leases_view WHERE lease_id = $1 AND workspace_id = $2`, p.LeaseID, env.WorkspaceID)
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM leases_view WHERE resource_uri = $1 AND workspace_id = $2`, p.ResourceURI, env.WorkspaceID)
		return err

	case core.EventArtifactCreated:
		var p core.ArtifactCreatedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		sourcesJSON, _ := json.Marshal(env.Taint.Sources)
		if _, err := tx.Exec(ctx, `
			INSERT INTO artifacts_view (
				artifact_id, workspace_id, kind, title, latest_version, mime_type, tainted, taint_sources, updated_seq
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
			ON CONFLICT (artifact_id) DO UPDATE SET
				latest_version = GREATEST(artifacts_view.latest_version, EXCLUDED.latest_version),
				tainted = artifacts_view.tainted OR EXCLUDED.tainted,
				updated_seq = EXCLUDED.updated_seq`,
			p.ArtifactID, env.WorkspaceID, p.Kind, p.Title, p.Version, p.MimeType,
			env.Taint.Tainted, string(sourcesJSON), env.Seq,
		); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO artifact_versions (
				artifact_id, version, base_version, patch_format, content_or_patch, sha256, author_id, tainted, taint_sources, created_seq
			) VALUES ($1,$2,NULL,'replace',$3,$4,$5,$6,$7,$8)
			ON CONFLICT (artifact_id, version) DO NOTHING`,
			p.ArtifactID, p.Version, p.Content, p.SHA256, env.Actor.ID,
			env.Taint.Tainted, string(sourcesJSON), env.Seq,
		)
		return err

	case core.EventArtifactPatched:
		var p core.ArtifactPatchedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		sourcesJSON, _ := json.Marshal(env.Taint.Sources)
		if _, err := tx.Exec(ctx, `
			INSERT INTO artifact_versions (
				artifact_id, version, base_version, patch_format, content_or_patch, sha256, author_id, tainted, taint_sources, created_seq
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
			ON CONFLICT (artifact_id, version) DO NOTHING`,
			p.ArtifactID, p.NewVersion, p.BaseVersion, p.PatchFormat, p.Patch, p.SHA256, env.Actor.ID,
			env.Taint.Tainted, string(sourcesJSON), env.Seq,
		); err != nil {
			return err
		}
		existing, err := loadArtifactTaintTx(ctx, tx, env.WorkspaceID, p.ArtifactID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				existing = core.Taint{}
			} else {
				return err
			}
		}
		merged := core.PropagateTaint(env.Actor.TrustTier, []core.Taint{existing, env.Taint}, "")
		mergedJSON, _ := json.Marshal(merged.Sources)
		_, err = tx.Exec(ctx, `
			UPDATE artifacts_view
			SET latest_version = GREATEST(latest_version, $1),
			    tainted = $2,
			    taint_sources = $3,
			    updated_seq = $4
			WHERE artifact_id = $5 AND workspace_id = $6`,
			p.NewVersion, merged.Tainted, string(mergedJSON), env.Seq, p.ArtifactID, env.WorkspaceID,
		)
		return err

	case core.EventVerificationStarted:
		var p core.VerificationStartedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			UPDATE tasks_view SET state = $1, updated_seq = $2 WHERE task_id = $3 AND workspace_id = $4`,
			core.TaskStateVerifying, env.Seq, p.TaskID, env.WorkspaceID,
		)
		return err

	case core.EventVerificationPassed:
		var p core.VerificationPassedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			UPDATE tasks_view SET state = $1, updated_seq = $2 WHERE task_id = $3 AND workspace_id = $4`,
			core.TaskStateCompleted, env.Seq, p.TaskID, env.WorkspaceID,
		)
		return err

	case core.EventVerificationFailed:
		var p core.VerificationFailedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		nextState := core.TaskStateFailed
		if p.RetryEligible {
			nextState = core.TaskStateQueued
		}
		_, err := tx.Exec(ctx, `
			UPDATE tasks_view SET state = $1, updated_seq = $2 WHERE task_id = $3 AND workspace_id = $4`,
			nextState, env.Seq, p.TaskID, env.WorkspaceID,
		)
		return err

	case core.EventTaskSpendRecorded:
		var p core.TaskSpendPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			UPDATE tasks_view SET cost_usd = $1, updated_seq = $2 WHERE task_id = $3 AND workspace_id = $4`,
			p.TotalCostUSD, env.Seq, p.TaskID, env.WorkspaceID,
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
		if _, err := tx.Exec(ctx, `
			UPDATE gates_view SET status = 'resolved', resolution_json = $1, resolved_seq = $2
			WHERE gate_id = $3 AND workspace_id = $4`,
			string(resJSON), env.Seq, p.GateID, env.WorkspaceID,
		); err != nil {
			return err
		}
		if p.TaskID != "" {
			nextState := core.TaskStateQueued
			switch p.Decision {
			case "abort":
				nextState = core.TaskStateCancelled
			case "reject":
				nextState = core.TaskStateFailed
			case "approve", "edit_and_resume":
				nextState = core.TaskStateQueued
			}
			_, err := tx.Exec(ctx, `
				UPDATE tasks_view SET state = $1, updated_seq = $2 WHERE task_id = $3 AND workspace_id = $4`,
				nextState, env.Seq, p.TaskID, env.WorkspaceID,
			)
			return err
		}

	case core.EventDecisionPinned:
		var p core.DecisionPinnedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO decisions_view (decision_id, workspace_id, scope, statement, rationale, supersedes_id, created_seq)
			VALUES ($1,$2,$3,$4,$5,$6,$7)
			ON CONFLICT (decision_id) DO UPDATE SET
				scope = EXCLUDED.scope,
				statement = EXCLUDED.statement,
				rationale = EXCLUDED.rationale,
				supersedes_id = EXCLUDED.supersedes_id,
				created_seq = EXCLUDED.created_seq`,
			p.DecisionID, env.WorkspaceID, p.Scope, p.Statement, nullStr(p.Rationale), nullStr(p.SupersedesID), env.Seq,
		)
		return err

	case core.EventDecisionUnpinned:
		var p core.DecisionUnpinnedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM decisions_view WHERE decision_id = $1 AND workspace_id = $2`, p.DecisionID, env.WorkspaceID)
		return err

	case core.EventMessagePosted:
		var p core.MessagePostedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return err
		}
		mentionsJSON, _ := json.Marshal(p.Mentions)
		refsJSON, _ := json.Marshal(p.ArtifactRefs)
		threadID := p.ThreadID
		if threadID == "" {
			threadID = "thread_general"
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO messages_view (message_id, workspace_id, thread_id, task_id, author_id, body, mentions_json, artifact_refs_json, tainted, created_seq)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
			ON CONFLICT (message_id) DO NOTHING`,
			p.MessageID, env.WorkspaceID, threadID, nullStr(p.TaskID), env.Actor.ID, p.Body,
			string(mentionsJSON), string(refsJSON), env.Taint.Tainted, env.Seq,
		)
		return err
	}
	return nil
}

func parseEventTime(raw string) time.Time {
	if parsed, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return parsed.UTC()
	}
	return time.Now().UTC()
}

func loadArtifactTaintTx(ctx context.Context, tx pgx.Tx, workspaceID, artifactID string) (core.Taint, error) {
	var tainted bool
	var sourcesJSON string
	err := tx.QueryRow(ctx, `
		SELECT tainted, taint_sources::text FROM artifacts_view WHERE artifact_id = $1 AND workspace_id = $2`,
		artifactID, workspaceID,
	).Scan(&tainted, &sourcesJSON)
	if err != nil {
		return core.Taint{}, err
	}
	var sources []string
	_ = json.Unmarshal([]byte(sourcesJSON), &sources)
	return core.Taint{Tainted: tainted, Sources: sources}, nil
}

func mergeTaskTaintTx(ctx context.Context, tx pgx.Tx, workspaceID, taskID string, incoming core.Taint) error {
	if !incoming.Tainted {
		return nil
	}
	var existingTainted bool
	var existingJSON string
	if err := tx.QueryRow(ctx, `SELECT tainted, taint_sources::text FROM tasks_view WHERE task_id = $1 AND workspace_id = $2`, taskID, workspaceID).Scan(&existingTainted, &existingJSON); err != nil {
		return nil
	}
	var existingSources []string
	_ = json.Unmarshal([]byte(existingJSON), &existingSources)
	merged := core.PropagateTaint(core.TrustT1Sandboxed, []core.Taint{{Tainted: existingTainted, Sources: existingSources}, incoming}, "")
	mergedJSON, _ := json.Marshal(merged.Sources)
	_, err := tx.Exec(ctx, `UPDATE tasks_view SET tainted = $1, taint_sources = $2 WHERE task_id = $3 AND workspace_id = $4`,
		merged.Tainted, string(mergedJSON), taskID, workspaceID)
	return err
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

	rows, err := s.pool.Query(ctx, `SELECT state, COUNT(*) FROM tasks_view WHERE workspace_id = $1 GROUP BY state`, workspaceID)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var state string
			var cnt int
			if err := rows.Scan(&state, &cnt); err == nil {
				stats.TasksByState[state] = cnt
			}
		}
	}
	return stats, nil
}

// ListWorkspaces returns sorted distinct workspace IDs recorded in events or tenants, always including "default".
func (s *Store) ListWorkspaces(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT workspace_id FROM (
			SELECT workspace_id FROM events
			UNION
			SELECT workspace_id FROM tenants
		) sub ORDER BY workspace_id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[string]bool{"default": true}
	out := []string{"default"}
	for rows.Next() {
		var ws string
		if err := rows.Scan(&ws); err == nil && ws != "" && !seen[ws] {
			seen[ws] = true
			out = append(out, ws)
		}
	}
	return out, rows.Err()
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
